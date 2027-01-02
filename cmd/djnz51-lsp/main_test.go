package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPositions(t *testing.T) {
	s := "α😀x\r\n\t漢\rZ\n"
	for i, want := range map[int]position{0: {0, 0}, 2: {0, 1}, 6: {0, 3}, 7: {0, 4}, 9: {1, 0}, 10: {1, 1}, 13: {1, 2}, 14: {2, 0}, 16: {3, 0}} {
		if p, e := location(s, i); e != nil || p != want {
			t.Fatal(i, p, e)
		}
		if j, e := offset(s, want); e != nil || j != i {
			t.Fatal(want, j, e)
		}
	}
	if _, e := offset(s, position{0, 2}); e == nil {
		t.Fatal("split emoji")
	}
	got, e := apply(s, []change{{&span{position{0, 1}, position{1, 1}}, "💡"}, {&span{position{0, 3}, position{0, 4}}, "!"}})
	if e != nil || got != "α💡!\rZ\n" {
		t.Fatal(got, e)
	}
}
func TestHeaders(t *testing.T) {
	for _, s := range []string{"Content-Length: -1", "Content-Length: 999999999", "Content-Length: 5\r\ncontent-length: 2", "Content-Length: 1", "bad", "X: " + strings.Repeat("x", 5000)} {
		if _, e := frame(bufio.NewReader(strings.NewReader(s + "\r\n\r\n"))); e == nil {
			t.Fatal("accepted invalid frame")
		}
	}
}

type client struct {
	t *testing.T
	w io.Writer
	r *bufio.Reader
}

func (c client) send(method string, id int, p any) {
	m := object{"method": method, "params": p}
	if id != 0 {
		m["id"] = id
	}
	if e := write(c.w, m); e != nil {
		c.t.Fatal(e)
	}
}
func (c client) receive() object {
	c.t.Helper()
	ch := make(chan input, 1)
	go func() { body, e := frame(c.r); ch <- input{body, e} }()
	select {
	case in := <-ch:
		var m object
		if in.err != nil || json.Unmarshal(in.body, &m) != nil || m["jsonrpc"] != "2.0" {
			c.t.Fatal(string(in.body), in.err)
		}
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatal("response timed out")
	}
	return nil
}
func (c client) expectError(code int) {
	c.t.Helper()
	m := c.receive()
	e, ok := m["error"].(map[string]any)
	if !ok || e["code"] != float64(code) {
		c.t.Fatal(m)
	}
}
func (c client) init() {
	c.send("initialize", 1, object{})
	if m := c.receive(); m["result"] == nil {
		c.t.Fatal(m)
	}
	c.send("initialized", 0, object{})
}
func (c client) stop() {
	c.send("shutdown", 9, nil)
	if m := c.receive(); m["id"] != float64(9) || m["error"] != nil {
		c.t.Fatal(m)
	}
	c.send("exit", 0, nil)
}
func TestExecutable(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "djnz51-lsp")
	if out, e := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); e != nil {
		t.Fatalf("%s %v", out, e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	var log bytes.Buffer
	cmd.Stderr = &log
	w, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	r, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	c := client{t, w, bufio.NewReader(r)}
	io.WriteString(w, "Content-Length: 1\r\n\r\n{")
	c.expectError(-32700)
	c.send("textDocument/hover", 5, nil)
	c.expectError(-32002)
	c.init()
	c.send("unknown", 2, nil)
	c.expectError(-32601)
	c.stop()
	if e = cmd.Wait(); e != nil {
		t.Fatal(e, log.String())
	}
}

// A deliberately slow analyzer exercises scheduling without imitating C.
type probe struct {
	path    string
	started chan struct{}
}

func (p probe) capabilities() object { return object{"hoverProvider": true} }
func (p probe) check(ctx context.Context, s snapshot) reports {
	d, ok := s[p.path]
	if !ok {
		return reports{}
	}
	if d.Version == 1 {
		close(p.started)
		<-ctx.Done()
	}
	return reports{d.URI: {{Message: d.Text}}}
}
func (p probe) query(ctx context.Context, s snapshot, _ string, params json.RawMessage) (any, error) {
	if string(params) == "null" {
		<-ctx.Done()
	}
	data, e := s.read(p.path)
	return string(data), e
}
func TestLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a #é.h")
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	p := probe{path, make(chan struct{})}
	r, w := io.Pipe()
	out, in := io.Pipe()
	defer r.Close()
	defer w.Close()
	defer out.Close()
	defer in.Close()
	done := make(chan error, 1)
	go func() { done <- serve(r, in, p) }()
	c := client{t, w, bufio.NewReader(out)}
	c.init()
	c.send("textDocument/didOpen", 0, object{"textDocument": document{uri, 1, "😀a"}})
	select {
	case <-p.started:
	case <-time.After(time.Second):
		t.Fatal("no analysis")
	}
	for _, v := range []int{2, 3, 4, 2} {
		c.send("textDocument/didChange", 0, object{"textDocument": document{URI: uri, Version: v}, "contentChanges": []change{{&span{position{0, 2}, position{0, 3}}, string(rune('a' + v))}}})
	}
	m := c.receive()["params"].(map[string]any)
	if m["version"] != float64(4) || m["diagnostics"].([]any)[0].(map[string]any)["message"] != "😀e" {
		t.Fatal(m)
	}
	c.send("textDocument/hover", 2, nil)
	c.send("$/cancelRequest", 0, object{"id": 2})
	c.expectError(-32800)
	for _, want := range []string{"😀e", "disk"} {
		c.send("textDocument/hover", 3, object{})
		if m := c.receive(); m["result"] != want {
			t.Fatal(m)
		}
		if want == "disk" {
			break
		}
		if e := os.WriteFile(path, []byte("disk"), 0600); e != nil {
			t.Fatal(e)
		}
		c.send("textDocument/didClose", 0, object{"textDocument": document{URI: uri}})
		if ds := c.receive()["params"].(map[string]any)["diagnostics"].([]any); len(ds) != 0 {
			t.Fatal(ds)
		}
	}
	c.stop()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func BenchmarkPositionAtEnd(b *testing.B) {
	text := strings.Repeat("int count; /* 😃 */\r\n", 10000)
	b.ResetTimer()
	for b.Loop() {
		_, _ = location(text, len(text)-3)
	}
}

func BenchmarkEditAtEnd(b *testing.B) {
	text := strings.Repeat("int count; /* 😃 */\r\n", 10000)
	changes := []change{{Range: &span{position{9999, 4}, position{9999, 9}}, Text: "value"}}
	b.ResetTimer()
	for b.Loop() {
		_, _ = apply(text, changes)
	}
}
