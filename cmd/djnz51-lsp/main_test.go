package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	if m := c.response(9); m["error"] != nil || m["result"] != nil {
		c.t.Fatal(m)
	}
	c.send("exit", 0, nil)
}
func TestExecutable(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "djnz51-lsp.exe")
	if out, e := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); e != nil {
		t.Fatalf("%s %v", out, e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	c := client{t, w, bufio.NewReader(r)}
	io.WriteString(w, "Content-Length: 1\r\n\r\n{")
	c.expectError(-32700)
	for _, id := range []any{true, object{}, nil, 1.5} {
		if err := write(w, object{"method": "initialize", "params": object{}, "id": id}); err != nil {
			t.Fatal(err)
		}
		c.expectError(-32600)
	}
	for _, params := range []any{nil, "bad", object{"workspaceFolders": 7}} {
		c.send("initialize", 1, params)
		c.expectError(-32602)
	}
	c.send("textDocument/hover", 5, nil)
	c.expectError(-32002)
	root := t.TempDir()
	caps := object{"workspace": object{"didChangeWatchedFiles": object{"dynamicRegistration": true}}}
	c.send("initialize", 1, object{"workspaceFolders": []object{{"uri": fileURI(root), "name": "demo"}}, "capabilities": caps})
	start := c.response(1)
	if start["result"].(object)["serverInfo"].(object)["name"] != "djnz51-lsp" {
		t.Fatal(start)
	}
	c.send("initialized", 0, object{})
	watch := c.receive()
	if watch["method"] != "client/registerCapability" || watch["id"] == nil {
		t.Fatal(watch)
	}
	if err := write(w, object{"id": watch["id"], "result": nil}); err != nil {
		t.Fatal(err)
	}
	c.send("unknown", 2, nil)
	c.expectError(-32601)
	c.exercise(root)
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

func (p probe) initialize(initializeParams) object { return object{"hoverProvider": true} }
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
	files := fileSet{open: s, disk: map[string]fileContent{}}
	data := files.lookup(p.path)
	return data.text, data.err
}
func TestLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a #é.h")
	uri := fileURI(path)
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
	// The same ID can have different valid JSON spellings. Number 7 must
	// remain distinct from string "7" while both requests are outstanding.
	if err := write(w, object{"id": json.RawMessage(`"\u0037"`), "method": "textDocument/hover", "params": nil}); err != nil {
		t.Fatal(err)
	}
	c.send("textDocument/hover", 7, object{})
	c.send("$/cancelRequest", 0, object{"id": "7"})
	if m := c.receive(); m["id"] != "7" || m["error"].(object)["code"] != float64(-32800) {
		t.Fatal(m)
	}
	if m := c.response(7); m["result"] != "😀e" {
		t.Fatal(m)
	}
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

// A client may receive diagnostics for any project file between responses.
func (c client) response(id int) object {
	c.t.Helper()
	for {
		m := c.receive()
		if m["method"] == "textDocument/publishDiagnostics" {
			continue
		}
		if m["id"] != float64(id) {
			c.t.Fatalf("expected response %d, got %v", id, m)
		}
		return m
	}
}

func (c client) diagnostics(uri string, version int, want string) []diagnostic {
	c.t.Helper()
	for {
		m := c.receive()
		if m["method"] != "textDocument/publishDiagnostics" {
			c.t.Fatal(m)
		}
		params := m["params"].(object)
		if params["uri"] != uri {
			continue
		}
		if params["version"] != float64(version) {
			c.t.Fatalf("expected diagnostics version %d, got %v", version, params)
		}
		var ds []diagnostic
		raw, _ := json.Marshal(params["diagnostics"])
		if json.Unmarshal(raw, &ds) != nil || ds == nil {
			c.t.Fatal(params)
		}
		if want == "" && len(ds) != 0 || want != "" && (len(ds) != 1 ||
			ds[0].Source != "djnz51" || ds[0].Severity != 1 || ds[0].Message != want) {
			c.t.Fatalf("expected %q, got %v", want, ds)
		}
		return ds
	}
}

// Exercise the built binary, its real reader and its real worker scheduling.
// Neither the source nor the first version of the header exists on disk.
func (c client) exercise(root string) {
	t := c.t
	writeFile := func(name, value string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	writeFile(configName, "target='efm8bb3'\n")
	file := fileURI(filepath.Join(root, "main #é.c"))
	header := fileURI(filepath.Join(root, "types.h"))
	open := func(uri, text string) {
		c.send("textDocument/didOpen", 0, object{"textDocument": document{uri, 1, text}})
	}
	edit := func(uri string, v int, changes ...change) {
		c.send("textDocument/didChange", 0, object{"textDocument": document{URI: uri, Version: v}, "contentChanges": changes})
	}
	source := "#include \"types.h\"\r\nint f(struct S *s) { /*😀*/ return s->ok; }\r\n"
	open(file, source)
	c.diagnostics(file, 1, `include "types.h" not found`)
	good := "struct S { int ok; };\n"
	unsaved := strings.Replace(header, "file://", "untitled:", 1)
	open(unsaved, good)
	c.diagnostics(file, 1, "")
	edit(unsaved, 2, change{Text: "struct S { int other; };\n"})
	ds := c.diagnostics(file, 1, `unknown field "ok"`)
	pos, _ := location(source, strings.Index(source, "ok"))
	if ds[0].Range.Start != pos || ds[0].Range.End.Character != pos.Character+2 {
		t.Fatal(ds)
	}
	writeFile("types.h", good)
	// A first save can replace a named untitled buffer with a regular
	// document at the same path. A late close belongs to the old URI.
	open(header, good)
	c.send("textDocument/didClose", 0, object{"textDocument": object{"uri": unsaved}})
	c.diagnostics(file, 1, "")
	edit(header, 2, change{Text: "struct S { int saved; };\n"})
	c.diagnostics(file, 1, `unknown field "ok"`)
	c.send("textDocument/didClose", 0, object{"textDocument": object{"uri": header}})
	c.diagnostics(file, 1, "")
	// A burst followed by an older version must not overwrite the newest edit.
	for v := 2; v <= 14; v++ {
		edit(file, v, change{Text: strings.Replace(source, "ok", fmt.Sprintf("bad%d", v), 1)})
	}
	edit(file, 10, change{Text: source})
	ds = c.diagnostics(file, 14, `unknown field "bad14"`)
	edit(file, 15, change{Range: &ds[0].Range, Text: "ok"})
	c.diagnostics(file, 15, "")
	at := object{"textDocument": object{"uri": file}, "position": pos}
	c.send("textDocument/definition", 3, at)
	loc := c.response(3)["result"].(object)
	if loc["uri"] != header || loc["range"].(object)["start"].(object)["character"] != float64(15) {
		t.Fatal(loc)
	}
	c.send("textDocument/hover", 4, at)
	if value := c.response(4)["result"].(object)["contents"].(object)["value"].(string); !strings.Contains(value, "int ok\n16-bit") {
		t.Fatal(value)
	}
	sentinel := source + "#ifdef __EFM8BB3__\n#error BB3\n#endif\n"
	edit(file, 16, change{Text: sentinel})
	c.diagnostics(file, 16, "#error BB3")
	writeFile(configName, "target='efm8sb1'\n")
	c.send("workspace/didChangeWatchedFiles", 0, object{"changes": []object{{"uri": fileURI(filepath.Join(root, configName)), "type": 2}}})
	c.diagnostics(file, 16, "")
	writeFile("types.h", "struct S { int other; };\n")
	c.send("textDocument/didSave", 0, object{"textDocument": object{"uri": file}})
	c.diagnostics(file, 16, `unknown field "ok"`)
	// Request an uncached large translation unit and immediately cancel it.
	var large strings.Builder
	for i := 0; i < 2500; i++ {
		fmt.Fprintf(&large, "int item%d;\n", i)
	}
	edit(file, 17, change{Text: large.String()})
	c.send("textDocument/documentSymbol", 7, at)
	c.send("$/cancelRequest", 0, object{"id": 7})
	if m := c.response(7); m["error"].(object)["code"] != float64(-32800) {
		t.Fatal(m)
	}
	edit(file, 18, change{Text: "int valid;\n"})
	c.diagnostics(file, 18, "")
	c.send("textDocument/didClose", 0, object{"textDocument": object{"uri": file}})
	conf := fileURI(filepath.Join(root, configName))
	open(conf, "target='efm8sb1'\nunknown_option=4")
	c.diagnostics(conf, 1, `unknown project option "unknown_option"`)
	edit(conf, 2, change{Text: "target='efm8bb3'"})
	c.diagnostics(conf, 2, "")
	c.send("textDocument/didClose", 0, object{"textDocument": object{"uri": conf}})
}
