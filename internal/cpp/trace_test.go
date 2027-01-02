package cpp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/parse"
)

func TestTrackedPreprocessing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "two words.c")
	header := filepath.Join(filepath.Dir(path), "defs.h")
	files := map[string][]byte{
		path:   []byte("#include \"defs.h\"\r\n#line 61 \"claimed.c\"\r\n/* 😀 */ int x = F(x) + x + \\\r\n  x + Z;\r\n#undef Z\r\n#warning text\r\n"),
		header: []byte("#define F(a) ((a)+(a))\n#define Z unknown\n"),
	}
	data, trace, e := ProcessTracked(t.Context(), path, nil, nil, func(name string) ([]byte, error) {
		if b, ok := files[name]; ok {
			return b, nil
		}
		return nil, os.ErrNotExist
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(data), "int x = ((x)+(x)) + x +") {
		t.Fatal(string(data))
	}
	var origins []Spelling
	var lines []int
	for _, tok := range parse.Lex(string(data), path, func(_ parse.Token, msg string) { t.Fatal(msg) }) {
		if tok.Text != "x" && tok.Text != "unknown" {
			continue
		}
		var found bool
		for _, exp := range trace.Expanded {
			if exp.Line == tok.Line && exp.Col == tok.Col && exp.Text == tok.Text {
				original := trace.Tokens[exp.Origin]
				loc := trace.Lines[original.Row]
				if loc.File != "claimed.c" || loc.Path != path {
					t.Fatal(loc)
				}
				origins = append(origins, original)
				lines = append(lines, loc.Physical)
				found = true
			}
		}
		if !found {
			t.Fatalf("unmapped %v in %s", tok, data)
		}
	}
	if len(origins) != 6 || origins[1] != origins[2] || origins[0].Col >= origins[1].Col || origins[3].Col <= origins[2].Col || origins[4].Col != 3 || lines[4] != 4 || origins[5].Text != "Z" {
		t.Fatal(origins, lines)
	}
	if len(trace.Warnings) != 1 || trace.Warnings[0].Message != "text" {
		t.Fatal(trace.Warnings)
	}
}
func TestTraceParity(t *testing.T) {
	for _, file := range []string{"pixels/main.c", "threads/digits.c", "common/bb3_clock.h"} {
		path := filepath.Join("../../benchmarks", file)
		defs := []string{"__EFM8BB3__", "__DJNZ51_THREADS=2", "__DJNZ51_FAR_POINTERS__"}
		want, err := Process(path, nil, defs)
		if err != nil {
			t.Fatal(err)
		}
		got, tr, e := ProcessTracked(t.Context(), path, nil, defs, os.ReadFile, nil)
		if e != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", file, e)
		}
		for _, token := range tr.Tokens {
			if token.Row < 0 || token.Row >= len(tr.Lines) {
				t.Fatal(token)
			}
			line := tr.Lines[token.Row]
			text := tr.Sources.Files[line.Path][line.Physical-1]
			if token.Row == token.EndRow && (token.End > len(text)+1 || text[token.Col-1:token.End-1] != token.Text) {
				t.Fatalf("%v in %v %q", token, line, text)
			}
		}
	}
}

func TestTrackedFailurePrefix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.c")
	for _, tail := range []string{`F(1,`, `F(1,"hi`, `F(1)`, `"quote`} {
		src := []byte("#define F(x,y) ((x)+(y))\nint x = F(1,2);\nint y = " + tail)
		data, err := ProcessOverlay(path, nil, nil, map[string][]byte{path: src})
		if err == nil || data != nil {
			t.Fatalf("compiler accepted %q", tail)
		}
		prefix, tr, tracked := ProcessTracked(t.Context(), path, nil, nil, func(string) ([]byte, error) {
			return src, nil
		}, nil)
		if tracked == nil || tracked.Error() != err.Error() || !strings.Contains(string(prefix), "int x = ((1)+(2));") {
			t.Fatalf("expected %v and a usable prefix, got %v %q", err, tracked, prefix)
		}
		for _, exp := range tr.Expanded {
			if exp.Text == "x" && tr.Tokens[exp.Origin].Col != 5 {
				t.Fatalf("wrong prefix mapping %v", exp)
			}
		}
	}
}
