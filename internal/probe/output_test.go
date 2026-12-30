package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

type outputFunc func([]byte) (int, error)

func (f outputFunc) Write(b []byte) (int, error) { return f(b) }

func TestAsyncOutput(t *testing.T) {
	var out bytes.Buffer
	entered, release := make(chan struct{}), make(chan struct{})
	writer := outputFunc(func(b []byte) (int, error) {
		if out.Len() == 0 {
			close(entered)
			<-release
		}
		return out.Write(b)
	})
	err := withOutput(t.Context(), writer, func(ctx context.Context, w io.Writer) error {
		defer close(release)
		b := []byte("A")
		if _, err := w.Write(b); err != nil {
			return err
		}
		<-entered
		b[0] = 'B'
		if _, err := w.Write(b); err != nil {
			return err
		}
		b[0] = 'C'
		return nil
	})
	if err != nil || out.String() != "AB" {
		t.Fatal(out.String(), err)
	}
}

func TestOutputFailureCancelsPolling(t *testing.T) {
	err := withOutput(t.Context(), shortOutput{}, func(ctx context.Context, w io.Writer) error {
		if _, err := w.Write([]byte("a")); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			return errors.New("still polling")
		}
	})
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}

func TestOutputOverflow(t *testing.T) {
	release := make(chan struct{})
	err := withOutput(t.Context(), outputFunc(func(b []byte) (int, error) { <-release; return len(b), nil }), func(ctx context.Context, w io.Writer) error {
		defer close(release)
		for range 1026 {
			if _, err := w.Write([]byte("a")); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		t.Fatal("silently discarded output")
	}
}

func TestNonPicoResumeBeforeDrain(t *testing.T) {
	m := new(hostMonitor)
	m.ctl = 1
	m.direct[0xe3] = 3
	copy(m.ram[128:], []byte{2, 'a', '\n'})
	released := make(chan struct{})
	w := outputFunc(func(b []byte) (int, error) {
		select {
		case <-released:
			return len(b), nil
		case <-time.After(time.Second):
			return 0, errors.New("output blocked resume")
		}
	})
	err := withOutput(t.Context(), w, func(ctx context.Context, out io.Writer) error {
		defer close(released)
		s := DebugSession{cpu: debugCPU{newPort(m), context.Background()}, host: &hostConsole{0x456, 128, 32, out}}
		hit, err := s.Continue(ctx, []uint16{0x123}, time.Second)
		if !hit || m.resumes != 2 || m.ctl != 1 || m.debug[breakEnable] != 0 {
			return errors.New("failed to reach user breakpoint and disarm")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
