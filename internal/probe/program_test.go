package probe

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/target"
)

func TestPagePlan(t *testing.T) {
	read := func(base uint32, dst []byte) error {
		for i := range dst {
			dst[i] = 0xff
		}
		return nil
	}
	pages, err := planPages(ihex.Image{0: 1, 512: 0xff, 1025: 2}, 2047, false, read)
	if err != nil || len(pages) != 2 || pages[0].base != 1024 || pages[1].base != 0 || pages[0].data[1] != 2 {
		t.Fatal(len(pages), err)
	}
	for _, addr := range []uint32{2047, 2048} {
		if _, err := planPages(ihex.Image{addr: 0}, 2047, true, read); err == nil {
			t.Fatal(addr)
		}
	}
	if _, err := planPages(ihex.Image{2046: 0}, 2047, true, func(uint32, []byte) error { return nil }); err == nil {
		t.Fatal("accepted programmed lock byte")
	}
}

func TestSB1Program(t *testing.T) {
	profile, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		id, value byte
		opts      ProgramOptions
		failure   string
	}{
		{"sparse", 3, 0x42, ProgramOptions{}, ""},
		{"unchanged", 3, 0xff, ProgramOptions{}, ""},
		{"rewrite", 3, 0xff, ProgramOptions{Rewrite: true}, ""},
		{"preview", 3, 0x42, ProgramOptions{DryRun: true}, ""},
		{"wrong size", 6, 0x42, ProgramOptions{}, "derivative"},
		{"unknown", 0xff, 0x42, ProgramOptions{}, "derivative"},
		{"erase failed", 3, 0x42, ProgramOptions{}, "page erase rejected"},
		{"corruption", 3, 0x42, ProgramOptions{}, "verify at 0x0200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire packets
			var want bytes.Buffer
			write := func(op, v byte) {
				want.Write([]byte{0x17, op, 1, 0, 0, v})
				wire.replies = append(wire.replies, make([]byte, 4))
			}
			read := func(op, v byte) {
				want.Write([]byte{0x17, op, 0, 1, 0})
				wire.replies = append(wire.replies, []byte{v, 0, 0, 0, 0})
			}
			send := func(data ...byte) {
				for _, v := range data {
					write(1, v)
					read(2, 1)
				}
			}
			recv := func(v byte) { read(2, 1); read(0, v) }
			cmd := func(op byte, args ...byte) { write(3, 0xb4); send(op); recv(0x0d); send(args...) }
			page := bytes.Repeat([]byte{0xff}, 512)
			page[0], page[256] = 0x80, 1
			readPage := func() {
				for i := range 2 {
					cmd(6, byte(2+i), 0, 0)
					recv(0x0d)
					for _, v := range page[i*256 : i*256+256] {
						recv(v)
					}
				}
			}
			cmd(10, 0xa7, 1, 15)
			cmd(9, 0xe3, 1)
			recv(tc.id)
			cmd(10, 0xa7, 1, 0)
			if tc.id == 3 {
				readPage()
			}
			if tc.id == 3 && tc.name != "unchanged" && tc.name != "preview" {
				cmd(10, 0xb6, 1, 0x40)
				cmd(10, 0xff, 1, 0x80)
				cmd(10, 0xef, 1, 2)
				cmd(10, 0xa9, 1, 4)
				cmd(8, 1)
				recv(13)
				send(0)
				if tc.name == "erase failed" {
					recv(2)
				} else {
					recv(13)
					cmd(7, 2, 0, 1)
					recv(13)
					send(0x80)
					recv(13)
					if tc.value == 0xff {
						cmd(7, 3, 0, 1)
						recv(13)
						send(1)
					} else {
						cmd(7, 3, 0, 2)
						recv(13)
						send(1, tc.value)
					}
					recv(13)
					page[257] = tc.value
					if tc.name == "corruption" {
						page[0] = 0
					}
					readPage()
				}
			}
			err := newPort(usbC2{&wire}).program(context.Background(), profile, ihex.Image{0x301: tc.value}, tc.opts, io.Discard)
			if (err == nil) != (tc.failure == "") || err != nil && !strings.Contains(err.Error(), tc.failure) {
				t.Fatal(err)
			}
			if len(wire.replies) != 0 || !bytes.Equal(wire.Bytes(), want.Bytes()) {
				t.Fatalf("unexpected C2 traffic, got %d bytes, want %d", wire.Len(), want.Len())
			}
		})
	}
}

func TestBB3FlashSession(t *testing.T) {
	for _, tc := range []struct {
		device, derivative byte
		accept             bool
	}{
		{0x34, 1, true}, {0x34, 4, true}, {0x34, 5, false}, {0x34, 0x41, false}, {0x34, 0, false}, {0x25, 1, false},
	} {
		t.Run(fmt.Sprintf("%02x-%02x", tc.device, tc.derivative), func(t *testing.T) {
			t.Parallel()
			b := &debugBus{replies: []byte{0x0d, tc.derivative}}
			connect := func(run operation) error { return run(newPort(b), Identification{DeviceID: tc.device}) }
			ctx := context.Background()
			ran := false
			err := withFlash(ctx, connect, "efm8bb31f64g", func(p c2Port) error {
				ran = true
				return p.prepareBB3(ctx)
			})
			if ran != tc.accept || (err == nil) != tc.accept {
				t.Fatal(ran, err)
			}
			var want [][2]byte
			if tc.device == 0x34 {
				want = [][2]byte{{2, 2}, {2, 4}, {2, 1}, {0xb4, 9}, {0xb4, 0xad}, {0xb4, 1}}
				if tc.accept {
					want = append(want, [2]byte{0xff, 0x80}, [2]byte{0xef, 2}, [2]byte{0xa9, 0})
				}
				want = append(want, [2]byte{2, 2}, [2]byte{2, 0})
			}
			if !slices.Equal(b.writes, want) {
				t.Fatalf("C2 writes %x, want %x", b.writes, want)
			}
		})
	}
}

func TestBB3SecurityPage(t *testing.T) {
	profile, err := target.Parse("efm8bb31f64g")
	if err != nil {
		t.Fatal(err)
	}
	read := func(base uint32, data []byte) error {
		if base != 0xf800 {
			t.Fatalf("unexpected page %#x", base)
		}
		return nil
	}
	pages, err := planPages(ihex.Image{0xf9ff: 42}, profile.FlashBytes, false, read)
	if err != nil || len(pages) != 1 || pages[0].data[511] != 42 {
		t.Fatal(pages, err)
	}
	for _, a := range []uint32{0xfa00, 0xfbff, 0xffff} {
		if _, err := planPages(ihex.Image{a: 42}, profile.FlashBytes, true, read); err == nil {
			t.Fatalf("accepted %#x", a)
		}
	}
}
