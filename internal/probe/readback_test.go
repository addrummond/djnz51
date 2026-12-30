package probe

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func TestVerifyReadback(t *testing.T) {
	// Probe identification, followed by FPCTL address and three control writes.
	ok := []byte{0, 0, 0, 0}
	ready := []byte{1, 0, 0, 0, 0}
	ack := []byte{0x0d, 0, 0, 0, 0}
	start := [][]byte{{0x42, 0, 0, 0}, {0xe5, 0x0c, 0, 0, 0, 0, 0, 0}, {6, 0, 0, 0}, ok, {0x25, 0, 0, 0, 0}, ok, {2, 0, 0, 0, 0}, ok, ok, ok, ok}
	// Exercise busy and not-ready polling, plus both acknowledgements.
	header := [][]byte{ok, ok, {2, 0, 0, 0, 0}, ready, {0, 0, 0, 0, 0}, ready, ack, ok, ready, ok, ready, ok, ready, ready, ack}
	restart := []byte{0x17, 3, 1, 0, 0, 2, 0x17, 1, 1, 0, 0, 2, 0x17, 1, 1, 0, 0, 0}
	for _, name := range []string{"sparse", "mismatch", "rejected", "cancel"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := &packets{}
			p.replies = append(p.replies, start...)
			expected := ihex.Image{0x80: 0x0d, 0x81: 0x22, 0x342: 0x99}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "cancel":
				// Cancel in the first status poll after issuing the read command.
				p.replies = append(p.replies, ok, ok, ready)
			case "rejected":
				p.replies = append(p.replies, header[:len(header)-1]...)
				p.replies = append(p.replies, []byte{2, 0, 0, 0, 0})
			default:
				p.replies = append(p.replies, header...)
				p.replies = append(p.replies, ready, ack, ready, []byte{0x22, 0, 0, 0, 0})
				p.replies = append(p.replies, header...)
				p.replies = append(p.replies, ready, []byte{0x99, 0, 0, 0, 0})
				if name == "mismatch" {
					expected[0x81] = 0x11
					expected[0x342] = 0xff
				}
			}
			p.replies = append(p.replies, ok, ok, ok)
			b := &cancelOnStatus{packets: p}
			if name == "cancel" {
				b.cancel = cancel
			}
			got, err := verify(ctx, func(run operation) error { return withC2(b, true, run) }, &Image{data: expected})
			if !bytes.HasSuffix(p.Bytes(), restart) || len(p.replies) != 0 {
				t.Fatalf("missing restart or unconsumed responses: %x, %v", p.Bytes(), err)
			}
			switch name {
			case "cancel":
				if !errors.Is(err, context.Canceled) || got != nil {
					t.Fatal(got, err)
				}
			case "rejected":
				if err == nil || !strings.Contains(err.Error(), "parameters rejected") || got != nil {
					t.Fatal(got, err)
				}
			case "mismatch":
				if err == nil || !strings.Contains(err.Error(), "2 of 3 bytes differ, first at 0x0081") || got[0x81] != 0x22 || got[0x342] != 0x99 {
					t.Fatal(got, err)
				}
			case "sparse":
				if err != nil || len(got) != 3 || got[0x80] != 0x0d || got[0x81] != 0x22 || got[0x342] != 0x99 {
					t.Fatal(got, err)
				}
			}
		})
	}
}

type cancelOnStatus struct {
	*packets
	cancel context.CancelFunc
}

func (b *cancelOnStatus) Write(cmd []byte) (int, error) {
	if b.cancel != nil && bytes.Equal(cmd, []byte{0x17, 2, 0, 1, 0}) {
		b.cancel()
	}
	return b.packets.Write(cmd)
}

func TestC2FullBlock(t *testing.T) {
	p := &packets{}
	ok := []byte{0, 0, 0, 0}
	ready := []byte{1, 0, 0, 0, 0}
	ack := []byte{0x0d, 0, 0, 0, 0}
	p.replies = [][]byte{ok, ok, ready, ready, ack, ok, ready, ok, ready, ok, ready, ready, ack}
	for i := range 256 {
		p.replies = append(p.replies, ready, []byte{byte(i), 0, 0, 0, 0})
	}
	port := newPort(usbC2{p})
	var dst [256]byte
	if err := port.readBlock(context.Background(), 0x1234, dst[:]); err != nil {
		t.Fatal(err)
	}
	for i, v := range dst {
		if v != byte(i) {
			t.Fatalf("offset %d got %d", i, v)
		}
	}
	// Only Block Read, address high and low, and zero (256-byte length)
	// may be written to FPDAT.
	var writes []byte
	for data := p.Bytes(); len(data) > 0; {
		n := 5 + int(data[2])
		if data[1] == 1 {
			writes = append(writes, data[5])
		}
		data = data[n:]
	}
	if !bytes.Equal(writes, []byte{6, 0x12, 0x34, 0}) {
		t.Fatal(writes)
	}
}
