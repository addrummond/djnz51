package probe

import (
	"context"
	"errors"
	"io"
)

// A single writer preserves output order. The debugger hands it owned
// copies only after resuming the target. Bound memory even for a blocked
// terminal and report overflow rather than silently dropping output.
type outputQueue struct {
	chunks chan []byte
	failed chan struct{}
	err    error
}

func (q *outputQueue) Write(b []byte) (int, error) {
	select {
	case <-q.failed:
		return 0, q.err
	default:
	}
	select {
	case q.chunks <- append([]byte(nil), b...):
		return len(b), nil
	default:
		return 0, errors.New("semihosting output queue full")
	}
}

// Drain before returning control to the interactive prompt. For standalone
// captures, wrap the entire session so cleanup precedes the final drain.
func withOutput(ctx context.Context, out io.Writer, run func(context.Context, io.Writer) error) error {
	if _, ok := out.(*outputQueue); ok {
		return run(ctx, out)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	q := &outputQueue{chunks: make(chan []byte, 1024), failed: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for b := range q.chunks {
			n, err := out.Write(b)
			if err == nil && n != len(b) {
				err = io.ErrShortWrite
			}
			if err != nil {
				q.err = err
				close(q.failed)
				cancel()
				return
			}
		}
	}()
	err := run(ctx, q)
	close(q.chunks)
	<-done
	if q.err != nil {
		if err == nil || err == context.Canceled || err == errWaitExpired {
			return q.err
		}
		if errors.Is(err, q.err) {
			return err
		}
		return errors.Join(err, q.err)
	}
	return err
}
