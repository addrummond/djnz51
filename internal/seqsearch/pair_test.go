package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

func TestPairWrites(t *testing.T) {
	var cpu emu.CPU
	for _, code := range []string{"\x08", "\x18", "\x78\xa5", "\xf8", "\xc8"} {
		copy(cpu.Code[:], code)
		op := instruction{code: code}
		for x := range uint32(1 << 17) {
			cpu.PC = 0
			cpu.SetDirect(0xe0, byte(x))
			cpu.SetDirect(0xd0, byte(x>>1)&128)
			cpu.IRAM[0] = byte(x >> 9)
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
			want := uint32(cpu.IRAM[0])<<9 | uint32(cpu.Direct(0xd0)&128)<<1 | uint32(cpu.Direct(0xe0))
			if got := step(op, x); got != want {
				t.Fatalf("%x state %x got %x want %x", code, x, got, want)
			}
		}
	}
}

func TestPairSearch(t *testing.T) {
	const plus = "\xe8\x34\x00"
	const minus = "\xe8\x34\xff"
	const save = "\xf8\xe8"
	for _, tc := range []struct {
		mask           uint32
		zero, ff, move int
	}{
		{registerMask | 511, 2, -1, 1},
		{registerMask | 256, 2, 2, 1},
		{511, 2, -1, 0},
	} {
		got := map[string]int{plus: -1, minus: -1, save: -1}
		err := searchPairs([]string{plus, minus, save}, 2, tc.mask, func(a, b string) { got[a] = len(b) })
		if err != nil || got[plus] != tc.zero || got[minus] != tc.ff || got[save] != tc.move {
			t.Fatalf("%v %v %v", tc, err, got)
		}
	}
}

func TestPairWindows(t *testing.T) {
	const listing = `0000  EE  L1  MOVAR [6]
0001  34 00  L1  ADDCI [0]
0003  2D  L2  ADDR [5]
0004  E4  L2  DB [228]
0005  EC  L3  MOVAR [4]
0006  34 00  L3  ADDCI [0]
0009  F8  L4  MOVRA [0]
000A  E4  L4  INLINE CLR A
000B  FA  L4  MOVRA [2]
000C  EA  L4  MOVAR [2]`
	got, err := windows(strings.NewReader(listing))
	if err != nil || !slices.Equal(got, []string{"\xe8\x34\x00", "\x34\x00\x28", "\xf8\xe8"}) {
		t.Fatalf("%x %v", got, err)
	}
}
