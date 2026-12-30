package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

// Exercise both packet codecs and the firmware dispatcher on each poll.
type uartProbe struct {
	bytes.Buffer
	server picoprobe.Server
	tx     bytes.Buffer
	baud   uint32
	target int
	stop   context.CancelFunc
}

func (u *uartProbe) Close() error                { return nil }
func (u *uartProbe) SetDeadline(time.Time) error { return nil }
func (u *uartProbe) Write(b []byte) (int, error) {
	var decoder picoprobe.Decoder
	var req, res picoprobe.Packet
	for _, v := range b {
		if decoder.Push(v, &req) {
			u.server.Handle(&req, &res)
			var buf picoprobe.Buffer
			u.Buffer.Write(res.Encode(&buf))
			return len(b), nil
		}
	}
	return 0, errors.New("invalid request")
}

func (u *uartProbe) Exchange(baud uint32, discard bool, tx, rx []byte) (int, error) {
	if baud != u.baud || discard || len(tx) > int(baud/1000) {
		return 0, errors.New("unexpected UART settings or oversized write")
	}
	if len(tx) > 0 {
		u.tx.Write(tx)
		return copy(rx, tx), nil
	}
	if u.tx.Len() == u.target {
		u.stop()
		return copy(rx, "done"), nil
	}
	return 0, nil
}

func TestPicoUART(t *testing.T) {
	for _, baud := range []int{1200, 115200} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		data := make([]byte, 115)
		for i := range data {
			data[i] = byte(i * 13)
		}
		u := &uartProbe{baud: uint32(baud), target: len(data), stop: cancel}
		u.server.UART = u
		p := picoLink{picoSerial: u}
		var out bytes.Buffer
		err := p.uartConsole(ctx, baud, bytes.NewReader(data), &out)
		cancel()
		if err != nil || !bytes.Equal(u.tx.Bytes(), data) || !bytes.Equal(out.Bytes(), append(data, "done"...)) {
			t.Fatalf("%d baud: TX %x RX %x err %v", baud, u.tx.Bytes(), out.Bytes(), err)
		}
	}
}

func TestPicoUARTBlockedInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer w.Close()
	u := &uartProbe{baud: 9600, stop: cancel}
	u.server.UART = u
	p := picoLink{picoSerial: u}
	var out bytes.Buffer
	if err := p.uartConsole(ctx, 9600, r, &out); err != nil || out.String() != "done" {
		t.Fatalf("out %q err %v", out.String(), err)
	}
}

func TestPicoUARTInputError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	r, w := io.Pipe()
	w.CloseWithError(io.ErrUnexpectedEOF)
	u := &uartProbe{baud: 9600, target: 1}
	u.server.UART = u
	p := picoLink{picoSerial: u}
	if err := p.uartConsole(ctx, 9600, r, io.Discard); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %v", err)
	}
}
