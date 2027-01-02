package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"time"
)

type diagnostic struct {
	Range    span   `json:"range"`
	Severity int    `json:"severity"`
	Source   string `json:"source"`
	Message  string `json:"message"`
}
type reports map[string][]diagnostic // keyed by URI
type backend interface {
	check(context.Context, snapshot) reports
	query(context.Context, snapshot, string, json.RawMessage) (any, error)
	initialize(initializeParams) object
}

type input struct {
	body []byte
	err  error
}
type analysis struct {
	epoch uint64
	data  reports
}
type request struct {
	msg    message
	ctx    context.Context
	cancel context.CancelFunc
	docs   snapshot
}
type result struct {
	req      *request
	response object
}

// The event loop owns document state and stdout. At most one analysis and
// one interactive request run concurrently. Pending edits collapse into one job.
func serve(r io.Reader, w io.Writer, b backend) error {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	incoming := make(chan input)
	go func() {
		reader := bufio.NewReader(r)
		for {
			body, e := frame(reader)
			select {
			case incoming <- input{body, e}:
			case <-ctx.Done():
				return
			}
			if e != nil {
				return
			}
		}
	}()
	docs := snapshot{}
	previous := reports{}
	var epoch uint64
	var cancel context.CancelFunc
	var timer *time.Timer
	var tick <-chan time.Time
	var ready, initialized, shutdown, watch bool
	checked := make(chan analysis, 1)
	results := make(chan result, 1)
	pending := map[string]*request{}
	var queue []*request
	var busy bool
	invalidate := func() {
		epoch++
		if cancel != nil {
			cancel()
		}
		ready = false
		if timer != nil {
			timer.Stop()
		}
		timer = time.NewTimer(45 * time.Millisecond)
		tick = timer.C
		for _, q := range pending {
			q.cancel()
		}
	}
	for {
		if ready && cancel == nil && !shutdown {
			ready = false
			c, finish := context.WithCancel(ctx)
			cancel = finish
			go func(s snapshot, v uint64) { defer finish(); checked <- analysis{v, b.check(c, s)} }(maps.Clone(docs), epoch)
		}
		for !busy && len(queue) > 0 {
			q := queue[0]
			queue[0] = nil
			queue = queue[1:]
			if q.ctx.Err() != nil {
				delete(pending, requestKey(q.msg.ID))
				if err := write(w, failure(q.msg.ID, -32800, "cancelled")); err != nil {
					return err
				}
				continue
			}
			busy = true
			go func() {
				v, e := b.query(q.ctx, q.docs, q.msg.Method, q.msg.Params)
				reply := success(q.msg.ID, v)
				if e != nil {
					reply = failure(q.msg.ID, -32602, e.Error())
				}
				results <- result{q, reply}
			}()
		}
		select {
		case <-tick:
			ready = true
			tick = nil
		case a := <-checked:
			cancel()
			cancel = nil
			if a.epoch != epoch || shutdown {
				continue
			}
			emit := func(uri string, ds []diagnostic) error {
				if ds == nil {
					ds = []diagnostic{}
				}
				params := object{"uri": uri, "diagnostics": ds}
				if p, e := documentPath(uri); e == nil {
					if d, ok := docs[p]; ok && d.URI == uri {
						params["version"] = d.Version
					}
				}
				return write(w, object{"method": "textDocument/publishDiagnostics", "params": params})
			}
			for uri := range previous {
				if _, ok := a.data[uri]; !ok {
					if err := emit(uri, nil); err != nil {
						return err
					}
				}
			}
			for uri, ds := range a.data {
				if err := emit(uri, ds); err != nil {
					return err
				}
			}
			previous = a.data
		case res := <-results:
			busy = false
			id := res.req.msg.ID
			delete(pending, requestKey(id))
			if res.req.ctx.Err() != nil {
				res.response = failure(id, -32800, "cancelled")
			}
			res.req.cancel()
			if err := write(w, res.response); err != nil {
				return err
			}
		case in := <-incoming:
			if in.err != nil {
				return in.err
			}
			var m message
			var reply object
			switch {
			case !json.Valid(in.body):
				reply = failure(nil, -32700, "parse error")
			case json.Unmarshal(in.body, &m) != nil || m.JSONRPC != "2.0" || !validID(m.ID):
				reply = failure(nil, -32600, "invalid request")
			case m.Method == "" && m.ID != nil && (m.Result != nil || m.Error != nil):
				// Never reply to a response, including a declined watcher request.
				continue
			case m.Method == "" || m.Result != nil || m.Error != nil:
				reply = failure(nil, -32600, "invalid request")
			case m.Method == "exit" && m.ID == nil:
				if shutdown {
					return nil
				}
				return errors.New("exit without shutdown")
			case shutdown:
				if m.ID != nil {
					reply = failure(m.ID, -32600, "already shut down")
				}
			case m.Method == "initialize" && !initialized && m.ID != nil:
				var params *initializeParams
				if json.Unmarshal(m.Params, &params) != nil || params == nil {
					reply = failure(m.ID, -32602, "invalid initialize parameters")
					break
				}
				watch = params.Capabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration
				caps := b.initialize(*params)
				initialized = true
				caps["textDocumentSync"] = object{"openClose": true, "change": 2, "save": true}
				reply = success(m.ID, object{"capabilities": caps, "serverInfo": object{"name": "djnz51-lsp"}})
			case !initialized:
				if m.ID != nil {
					reply = failure(m.ID, -32002, "not initialized")
				}
			case m.Method == "shutdown" && m.ID != nil:
				shutdown = true
				if cancel != nil {
					cancel()
				}
				for _, q := range pending {
					q.cancel()
				}
				reply = success(m.ID, nil)
				// Keep reading for exit after shutdown.
			case m.ID == nil:
				switch m.Method {
				case "initialized":
					if watch {
						watch = false
						reply = watchFiles()
					}
				case "$/cancelRequest":
					var p struct{ ID json.RawMessage }
					if json.Unmarshal(m.Params, &p) == nil {
						if q := pending[requestKey(p.ID)]; q != nil {
							q.cancel()
						}
					}
				case "workspace/didChangeWatchedFiles", "workspace/didChangeConfiguration":
					invalidate()
				case "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose", "textDocument/didSave":
					var p struct {
						TextDocument   document
						ContentChanges []change
					}
					if json.Unmarshal(m.Params, &p) != nil {
						continue
					}
					d := p.TextDocument
					path, e := documentPath(d.URI)
					if e != nil {
						continue
					}
					old, exists := docs[path]
					// First save can open the file: document before closing
					// its previous untitled: identity.
					if exists && old.URI != d.URI && m.Method != "textDocument/didOpen" {
						continue
					}
					switch m.Method {
					case "textDocument/didOpen":
						docs[path] = d
					case "textDocument/didChange":
						if !exists || d.Version <= old.Version {
							continue
						}
						d.Text, e = apply(old.Text, p.ContentChanges)
						if e != nil {
							continue
						}
						docs[path] = d
					case "textDocument/didClose":
						delete(docs, path)
					}
					invalidate()
				}
			case m.Method == "initialize":
				reply = failure(m.ID, -32600, "already initialized")
			case supported(m.Method):
				if len(pending) >= 64 || pending[requestKey(m.ID)] != nil {
					reply = failure(m.ID, -32600, "too many requests or duplicate ID")
					break
				}
				c, done := context.WithCancel(ctx)
				q := &request{m, c, done, maps.Clone(docs)}
				pending[requestKey(m.ID)] = q
				queue = append(queue, q)
			default:
				reply = failure(m.ID, -32601, "method not found")
			}
			if reply != nil {
				if err := write(w, reply); err != nil {
					return err
				}
			}
		}
	}
}

// Editors that support dynamic registration can report configuration and
// unopened dependency changes without a server-side polling loop.
func watchFiles() object {
	const id = "djnz51-watch"
	watchers := []object{{"globPattern": "**/*.c"}, {"globPattern": "**/*.h"}}
	for _, name := range configNames {
		watchers = append(watchers, object{"globPattern": "**/" + name})
	}
	registration := object{"id": id, "method": "workspace/didChangeWatchedFiles", "registerOptions": object{"watchers": watchers}}
	return object{"id": id, "method": "client/registerCapability", "params": object{"registrations": []object{registration}}}
}

func supported(method string) bool {
	switch method {
	case "textDocument/hover", "textDocument/definition", "textDocument/completion", "textDocument/signatureHelp", "textDocument/documentSymbol":
		return true
	}
	return false
}
func main() {
	if err := serve(os.Stdin, os.Stdout, &compiler{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
