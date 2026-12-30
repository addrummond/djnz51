package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/probe"
)

type testSession struct {
	pc     uint16
	breaks []uint16
}

func (s *testSession) CheckBreakpoints([]uint16) error { return nil }
func (s *testSession) Execute(_ context.Context, o probe.DebugOptions) (probe.DebugResult, error) {
	s.pc += uint16(o.Steps)
	return probe.DebugResult{PCs: []uint16{s.pc}}, nil
}
func (s *testSession) Continue(_ context.Context, addresses []uint16, _ time.Duration) (bool, error) {
	s.breaks = slices.Clone(addresses)
	if len(addresses) == 0 {
		return false, nil
	}
	s.pc = addresses[0]
	return true, nil
}

func TestDebugShell(t *testing.T) {
	var out, log bytes.Buffer
	s := &testSession{}
	in := strings.NewReader("break 0x100\nbreak 256\nbreak 3\nclear 3\ncontinue\nstep 2\npc\n")
	err := debugShell(t.Context(), s, probe.DebugOptions{Timeout: time.Second}, in, &out, &log)
	if err != nil || !strings.Contains(log.String(), "duplicate") || !slices.Equal(s.breaks, []uint16{256}) || strings.Count(out.String(), "PC=0x0102") != 2 {
		t.Fatal(err, out.String(), log.String())
	}
}

func TestDebugWeb(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	commands := make(chan webCommand)
	done := make(chan error, 1)
	detached := make(chan struct{})
	go func() {
		done <- webLoop(ctx, commands, time.Second, func(run func(debugSession) error) error {
			defer close(detached)
			return run(&testSession{})
		})
	}()
	h := debugHandler(ctx, "localhost", "/session/", nil, commands)
	request := func(origin, client, action string, status int) string {
		r := httptest.NewRequest("POST", "http://localhost/session/", strings.NewReader(`{"Client":"`+client+`","Action":"`+action+`","Breakpoints":[512]}`))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body)
		}
		return w.Body.String()
	}
	const origin = "http://localhost"
	request("http://other", "a", "attach", http.StatusForbidden)
	request(origin, "a", "step", 409)
	request(origin, "a", "attach", 200)
	request(origin, "b", "detach", 409)
	if got := request(origin, "a", "continue", 200); !strings.Contains(got, `"PCs":[512]`) {
		t.Fatal(got)
	}
	if got := request(origin, "a", "step", 200); !strings.Contains(got, `"PCs":[513]`) {
		t.Fatal(got)
	}
	request(origin, "a", "detach", 200)
	select {
	case <-detached:
	default:
		t.Fatal("detach acknowledged before cleanup")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInteractiveFlags(t *testing.T) {
	if err := runDebug([]string{"-web", "image.html", "-interactive"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "-web") {
		t.Fatal(err)
	}
}
