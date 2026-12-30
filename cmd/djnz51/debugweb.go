package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/addrummond/djnz51/internal/listing"
	"github.com/addrummond/djnz51/internal/probe"
)

type webCommand struct {
	Action, Client string
	Breakpoints    []uint16
	XRAM           *int
	reply          chan webReply
}
type webReply struct {
	probe.DebugResult
	State string
	err   error
}

func serveDebug(ctx context.Context, d probe.Device, path string, timeout time.Duration, log io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var page bytes.Buffer
	if err = listing.HardwarePage(&page, data); err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	host := ln.Addr().String()
	route := "/" + rand.Text() + "/"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	commands := make(chan webCommand)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, Handler: debugHandler(ctx, host, route, page.Bytes(), commands)}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln); cancel() }()
	fmt.Fprintf(log, "Open http://%s%s and click Attach C2 to halt the CPU. Use the exact listing for the running image. Ctrl-C exits.\n", host, route)
	err = webLoop(ctx, commands, timeout, func(run func(debugSession) error) error {
		return d.WithDebugSession(ctx, func(s *probe.DebugSession) error { return run(s) })
	})
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	if e := srv.Shutdown(shutdown); e != nil {
		srv.Close()
		err = errors.Join(err, e)
	}
	if e := <-stopped; !errors.Is(e, http.ErrServerClosed) {
		err = errors.Join(err, e)
	}
	return err
}

func debugHandler(ctx context.Context, host, route string, page []byte, commands chan<- webCommand) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Host != host || r.URL.Path != route {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+host || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "invalid debugger request", 403)
			return
		}
		var c webCommand
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&c) != nil || c.Client == "" {
			http.Error(w, "invalid command", 400)
			return
		}
		c.reply = make(chan webReply, 1)
		select {
		case commands <- c:
		case <-r.Context().Done():
			return
		case <-ctx.Done():
			http.Error(w, "debugger closed", 410)
			return
		}
		// The serial session loop always answers accepted commands, including detach.
		result := <-c.reply
		if result.err != nil {
			http.Error(w, result.err.Error(), 409)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
}

// Only this loop owns the probe. A browser must explicitly attach and
// keep its lease alive. A missing pagehide event cannot strand the CPU.
func webLoop(ctx context.Context, commands <-chan webCommand, timeout time.Duration, attach func(func(debugSession) error) error) error {
	var c webCommand
	for c.Action != "attach" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case c = <-commands:
		}
		if c.Action != "attach" {
			c.reply <- webReply{err: errors.New("attach first")}
		}
	}
	owner := c.Client
	err := attach(func(s debugSession) error {
		idle := time.NewTimer(30 * time.Second)
		defer idle.Stop()
		for {
			var result webReply
			switch {
			case c.Client != owner:
				result.err = errors.New("another tab owns the debugger")
			case c.Action == "detach":
				return nil
			case c.Action == "ping":
			default:
				var err error
				result, err = webExecute(ctx, s, c, timeout)
				if err != nil {
					return err
				}
			}
			if c.Client == owner {
				idle.Reset(30 * time.Second)
			}
			c.reply <- result
			c.reply = nil
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-idle.C:
				return errors.New("browser disconnected")
			case c = <-commands:
			}
		}
	})
	if c.reply != nil {
		c.reply <- webReply{State: "Detached", err: err}
	}
	return err
}

func webExecute(ctx context.Context, s debugSession, c webCommand, timeout time.Duration) (webReply, error) {
	o := probe.DebugOptions{Registers: true, IRAM: probe.MemoryRange{Count: 256}}
	if c.XRAM != nil {
		if *c.XRAM < 0 || *c.XRAM > 4096-32 {
			return webReply{err: errors.New("invalid XRAM window")}, nil
		}
		o.XRAM = probe.MemoryRange{Start: *c.XRAM, Count: 32}
	}
	state := "Halted"
	switch c.Action {
	case "attach", "inspect":
	case "step":
		o.Steps = 1
		state = "Stepped"
	case "continue":
		hit, err := s.Continue(ctx, c.Breakpoints, timeout)
		if err != nil {
			return webReply{}, err
		}
		state = "Timeout"
		if hit {
			state = "Breakpoint"
		}
	default:
		return webReply{err: errors.New("unknown action")}, nil
	}
	r, err := s.Execute(ctx, o)
	return webReply{DebugResult: r, State: state}, err
}
