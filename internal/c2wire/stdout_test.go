package c2wire

import "testing"

func TestC2DFraming(t *testing.T) {
	var d C2DDecoder
	var ns uint64
	var seq uint32
	var got []byte
	send := func(b byte, tick uint64, skip int) {
		widths := []uint64{8, 1}
		for i := range 8 {
			if b&(1<<i) != 0 {
				widths = append(widths, 3, 1)
			} else {
				widths = append(widths, 1, 3)
			}
		}
		widths = append(widths, 1, 8)
		for i, w := range widths {
			seq++
			if i != skip {
				if v, ok := d.Edge(ns, i%2 == 1, seq); ok {
					got = append(got, v)
				}
			}
			ns += w * tick
		}
	}
	for i := range 20 {
		send(0x55, 100, i)
		send(0xa3, 100, -1)
		if len(got) != 1 || got[0] != 0xa3 {
			t.Fatalf("dropped edge %d: %x", i, got)
		}
		got = nil
	}
	for i := range 256 {
		send(byte(i), uint64(100+i), -1)
		if len(got) != 1 || got[0] != byte(i) {
			t.Fatalf("byte %x: %x", i, got)
		}
		got = nil
	}
}
