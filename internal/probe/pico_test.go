package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

// Feed replies a byte at a time to exercise CDC fragmentation. Check each
// command and size, including the last partial chunk of a 256-byte block.
func TestPicoTransfer(t *testing.T) {
	host, dev := net.Pipe()
	defer host.Close()
	defer dev.Close()
	p := &picoLink{picoSerial: host}
	var data [256]byte
	for i := range data {
		data[i] = byte(i)
	}
	done := make(chan error, 1)
	go func() {
		done <- func() error {
			var dec picoprobe.Decoder
			var b picoprobe.Buffer
			var q picoprobe.Packet
			for _, op := range []byte{picoprobe.Send, picoprobe.Receive} {
				for off := 0; off < len(data); off += picoprobe.Max {
					for {
						if _, err := io.ReadFull(dev, b[:1]); err != nil {
							return err
						}
						if dec.Push(b[0], &q) {
							break
						}
					}
					chunk := data[off:min(off+picoprobe.Max, len(data))]
					want := chunk
					res := picoprobe.Packet{Seq: q.Seq}
					if op == picoprobe.Receive {
						want = []byte{byte(len(chunk))}
						res.N = copy(res.Data[:], chunk)
					}
					if q.Code != op || !bytes.Equal(want, q.Data[:q.N]) {
						return errors.New("wrong transfer")
					}
					for _, v := range res.Encode(&b) {
						if _, err := dev.Write([]byte{v}); err != nil {
							return err
						}
					}
				}
			}
			return nil
		}()
	}()
	if err := p.transfer(t.Context(), data[:], true); err != nil {
		t.Fatal(err)
	}
	var got [256]byte
	if err := p.transfer(t.Context(), got[:], false); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || got != data {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(p.transfer(ctx, got[:], true), context.Canceled) {
		t.Fatal("cancelled transfer attempted")
	}
}

func TestPicoService(t *testing.T) {
	host, dev := net.Pipe()
	defer host.Close()
	defer dev.Close()
	p := &picoLink{picoSerial: host}
	var out bytes.Buffer
	h := hostConsole{0x1234, 128, 32, &out}
	go func() {
		defer dev.Close()
		var b picoprobe.Buffer
		for i, code := range []byte{picoprobe.Start, picoprobe.Drain, picoprobe.Drain, picoprobe.Drain, picoprobe.Stop} {
			n := 6
			if i == 0 {
				n += 4
			}
			if _, err := io.ReadFull(dev, b[:n]); err != nil {
				return
			}
			if b[2] != code || i == 0 && !bytes.Equal(b[4:8], []byte{0x34, 0x12, 128, 32}) {
				return
			}
			r := picoprobe.Packet{Seq: b[1]}
			if i == 2 {
				r.N = copy(r.Data[:], "OK\n")
			}
			if i >= 3 {
				r.Code = picoprobe.Stopped
			}
			if _, err := dev.Write(r.Encode(&b)); err != nil {
				return
			}
		}
	}()
	err := p.service(t.Context(), &h, time.Time{})
	if err != errPicoStopped || out.String() != "OK\n" {
		t.Fatal(out.String(), err)
	}
}

func TestPicoCancelDrainsTail(t *testing.T) {
	host, dev := net.Pipe()
	defer host.Close()
	defer dev.Close()
	p := &picoLink{picoSerial: host}
	var out bytes.Buffer
	h := hostConsole{0x1234, 128, 127, &out}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		defer dev.Close()
		var b picoprobe.Buffer
		for i, op := range []byte{picoprobe.Start, picoprobe.Drain, picoprobe.Stop, picoprobe.Stop, picoprobe.Stop} {
			n := 6
			if i == 0 {
				n += 4
			}
			if _, err := io.ReadFull(dev, b[:n]); err != nil || b[2] != op {
				return
			}
			r := picoprobe.Packet{Seq: b[1]}
			if i == 1 {
				cancel()
			}
			if i > 0 && i < 4 {
				r.N = copy(r.Data[:], []byte{byte(i)})
			}
			if _, err := dev.Write(r.Encode(&b)); err != nil {
				return
			}
		}
	}()
	if err := p.service(ctx, &h, time.Time{}); err != context.Canceled || !bytes.Equal(out.Bytes(), []byte{1, 2, 3}) {
		t.Fatal(err, out.Bytes())
	}
}
