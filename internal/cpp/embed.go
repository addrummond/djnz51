package cpp

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The resource directory follows the physical input, even inside a #line
// remapping. Resources are raw bytes and never become listing source files.
type resources struct {
	file     string
	includes []string
}

func (p *processor) resource(r resources, name string, angled bool, limit uint64, probe bool) ([]byte, error) {
	dirs := r.includes
	if !angled && filepath.IsAbs(r.file) {
		dirs = append([]string{filepath.Dir(r.file)}, dirs...)
	}
	if filepath.IsAbs(name) {
		dirs = []string{""}
	}
	if probe {
		limit = min(limit, 1)
	}
	for _, dir := range dirs {
		path, err := filepath.Abs(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if p.trace != nil {
			data, err := p.trace.read(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			return data[:min(limit, uint64(len(data)))], nil
		}
		if data, ok := p.overlay[path]; ok {
			return data[:min(limit, uint64(len(data)))], nil
		}
		info, err := os.Stat(path)
		if os.IsNotExist(err) || err == nil && info.IsDir() {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("embed resource %q is not a regular file", name)
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, int64(min(limit, uint64(info.Size())))))
	}
	return nil, fmt.Errorf("embed resource %q not found", name)
}

// A parameter can contain commas and nested token groups. Quoted
// delimiters are part of a single preprocessing token.
func embedGroup(s string) (string, string, error) {
	if !strings.HasPrefix(s, "(") {
		return "", "", fmt.Errorf("expected ( in embed argument")
	}
	stack := []byte{')'}
	for i := 1; i < len(s); {
		end := tokenEnd(s, i)
		switch s[i:end] {
		case "(":
			stack = append(stack, ')')
		case "[":
			stack = append(stack, ']')
		case "{":
			stack = append(stack, '}')
		case ")", "]", "}":
			if s[i] != stack[len(stack)-1] {
				return "", "", fmt.Errorf("mismatched embed delimiter")
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return s[1:i], strings.TrimSpace(s[end:]), nil
			}
		}
		i = end
	}
	return "", "", fmt.Errorf("unterminated embed argument")
}

func (p *processor) embed(r resources, raw string, probe bool) (string, error) {
	s := strings.TrimSpace(raw)
	// Do not expand identifiers in a literal angle resource name.
	split := 0
	if strings.HasPrefix(s, "<") {
		if end := strings.IndexByte(s, '>'); end >= 0 {
			split = end + 1
		}
	}
	expanded, err := p.expand(s[split:])
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s[:split] + expanded)
	if len(s) < 3 || s[0] != '"' && s[0] != '<' {
		return "", fmt.Errorf("expected quoted or angle embed resource")
	}
	angled := s[0] == '<'
	close := byte('"')
	if angled {
		close = '>'
	}
	end := strings.IndexByte(s[1:], close) + 1
	if end < 2 {
		return "", fmt.Errorf("invalid embed resource name")
	}
	name := s[1:end]
	s = strings.TrimSpace(s[end+1:])
	params := map[string]string{}
	limit := ^uint64(0)
	for s != "" {
		key, rest := takeWord(s)
		if !identifier(key) {
			return "", fmt.Errorf("invalid embed parameter")
		}
		if strings.HasPrefix(key, "__") && strings.HasSuffix(key, "__") && len(key) > 4 {
			key = key[2 : len(key)-2]
		}
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, "::") {
			vendor, tail := takeWord(strings.TrimSpace(rest[2:]))
			if !identifier(vendor) {
				return "", fmt.Errorf("invalid prefixed embed parameter")
			}
			key += "::" + vendor
			rest = strings.TrimSpace(tail)
		}
		if _, ok := params[key]; ok {
			return "", fmt.Errorf("duplicate embed parameter %s", key)
		}
		switch key {
		case "prefix", "suffix", "limit", "if_empty":
		default:
			if probe {
				return "0", nil
			}
			return "", fmt.Errorf("unsupported embed parameter %s", key)
		}
		arg, tail, err := embedGroup(rest)
		if err != nil {
			return "", err
		}
		if key == "limit" {
			for i := 0; i < len(arg); {
				end := tokenEnd(arg, i)
				if arg[i:end] == "defined" {
					return "", fmt.Errorf("defined is invalid in embed limit")
				}
				i = end
			}
			c := predicate{rest: arg}
			v := c.expr(1, 0, true)
			if c.err != nil || strings.TrimSpace(c.rest) != "" || !v.unsigned && int64(v.bits) < 0 {
				return "", fmt.Errorf("expected nonnegative integer expression in embed limit")
			}
			limit = v.bits
		}
		params[key] = arg
		s = tail
	}
	data, err := p.resource(r, name, angled, limit, probe)
	if probe {
		if err != nil {
			return "0", nil
		}
		if len(data) == 0 {
			return "2", nil
		}
		return "1", nil
	}
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return params["if_empty"], nil
	}
	var out strings.Builder
	if prefix := params["prefix"]; prefix != "" {
		out.WriteString(prefix)
		out.WriteByte(' ')
	}
	for k, b := range data {
		if k > 0 {
			out.WriteByte(',')
		}
		out.WriteString(strconv.Itoa(int(b)))
	}
	if suffix := params["suffix"]; suffix != "" {
		out.WriteByte(' ')
		out.WriteString(suffix)
	}
	return out.String(), nil
}
