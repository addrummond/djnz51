package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// C2DConsole listens passively. GPIO v2 timestamps edges in the kernel,
// so delays between reads do not change the measured pulse widths.
func (d Direct) C2DConsole(ctx context.Context, out io.Writer, duration time.Duration) error {
	f, err := d.openEdges()
	if err != nil {
		return err
	}
	defer f.Close()
	if duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	// linux/gpio.h struct gpio_v2_line_event, including its reserved fields.
	const size = 48
	var events [size * 64]byte
	var decoder c2wire.C2DDecoder
	for {
		n, err := f.Read(events[:])
		if err != nil {
			if ctx.Err() != nil && errors.Is(err, os.ErrClosed) {
				return nil
			}
			return err
		}
		if n%size != 0 {
			return io.ErrUnexpectedEOF
		}
		for i := 0; i < n; i += size {
			event := events[i : i+size]
			ns := binary.NativeEndian.Uint64(event)
			id := binary.NativeEndian.Uint32(event[8:])
			seq := binary.NativeEndian.Uint32(event[16:])
			if b, ok := decoder.Edge(ns, id == 1, seq); ok {
				if count, e := out.Write([]byte{b}); e != nil {
					return e
				} else if count != 1 {
					return io.ErrShortWrite
				}
			}
		}
	}
}
