package main

import (
	"errors"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}
type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}
type change struct {
	Range *span  `json:"range"`
	Text  string `json:"text"`
}
type document struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
	Text    string `json:"text"`
}
type snapshot map[string]document

func pathOf(uri string) (string, error) {
	u, e := url.Parse(uri)
	if e != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsRune(u.Path, 0) {
		return "", errors.New("expected a local file URI")
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		p = strings.TrimPrefix(p, "/")
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		return "", errors.New("expected absolute file path")
	}
	return filepath.Clean(p), nil
}

// VS Code can associate a new untitled buffer with an absolute local path
// before its first save. Anonymous buffers have no include identity.
func documentPath(uri string) (string, error) {
	if path, ok := strings.CutPrefix(uri, "untitled:/"); ok {
		uri = "file:/" + path
	}
	return pathOf(uri)
}

// offset rejects split surrogate pairs. LSP clamps columns past the line end.
func offset(text string, p position) (int, error) {
	if p.Line < 0 || p.Character < 0 {
		return 0, errors.New("negative position")
	}
	i := 0
	for p.Line > 0 {
		n := strings.IndexAny(text[i:], "\r\n")
		if n < 0 {
			return 0, errors.New("line out of range")
		}
		i += n + 1
		if text[i-1] == '\r' && i < len(text) && text[i] == '\n' {
			i++
		}
		p.Line--
	}
	for p.Character > 0 && i < len(text) && text[i] != '\r' && text[i] != '\n' {
		r, n := utf8.DecodeRuneInString(text[i:])
		p.Character -= utf16.RuneLen(r)
		if p.Character < 0 {
			return 0, errors.New("split surrogate pair")
		}
		i += n
	}
	return i, nil
}
func location(text string, i int) (position, error) {
	if i < 0 || i > len(text) || (i < len(text) && !utf8.RuneStart(text[i])) {
		return position{}, errors.New("invalid byte offset")
	}
	var p position
	for j := 0; j < i; {
		r, n := utf8.DecodeRuneInString(text[j:])
		j += n
		switch r {
		case '\r', '\n':
			if r == '\r' && j < i && text[j] == '\n' {
				j++
			}
			p.Line++
			p.Character = 0
		default:
			p.Character += utf16.RuneLen(r)
		}
	}
	return p, nil
}
func apply(text string, changes []change) (string, error) {
	for _, c := range changes {
		if c.Range == nil {
			text = c.Text
			continue
		}
		a, e := offset(text, c.Range.Start)
		if e != nil {
			return "", e
		}
		b, e := offset(text, c.Range.End)
		if e != nil {
			return "", e
		}
		if b < a {
			return "", errors.New("reversed range")
		}
		text = text[:a] + c.Text + text[b:]
	}
	return text, nil
}
