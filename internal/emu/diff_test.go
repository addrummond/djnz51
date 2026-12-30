//go:build s51

package emu_test

import (
	"bytes"
	"context"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/emu"
)

// Each case is isolated. Using (seed, opcode) as the random stream makes a
// failure reproducible independently of the order in which cases are run.
func TestS51Instructions(t *testing.T) {
	option := func(key string, def uint64) uint64 {
		if s := os.Getenv(key); s != "" {
			n, err := strconv.ParseUint(s, 0, 64)
			if err != nil {
				t.Fatalf("invalid %s: %v", key, err)
			}
			return n
		}
		return def
	}
	start := option("DJNZ51_DIFF_SEED", 1)
	rounds := option("DJNZ51_DIFF_ROUNDS", 4)
	if rounds == 0 {
		t.Fatal("DJNZ51_DIFF_ROUNDS must be positive")
	}
	for i := range rounds {
		seed := start + i
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			var script bytes.Buffer
			var cases []outcome
			for op := range 256 {
				if op == 0xa5 { // reserved
					continue
				}
				cases = append(cases, oneStep(t, &script, seed, byte(op)))
			}
			out := reference(t, script.Bytes())
			stops := strings.Split(out, "\nStop at ")
			if len(stops) != len(cases)+1 {
				t.Fatalf("got %d of %d steps, last output:\n%s", len(stops)-1, len(cases), out[max(0, len(out)-500):])
			}
			for j, c := range cases {
				if err := c.compare(stops[j+1]); err != nil {
					t.Errorf("%s: %v", c.initial, err)
				}
			}
		})
	}
}

// Run one console script per seed. The 8052 model provides 256 bytes of
// internal RAM, including upper indirect RAM separate from SFRs.
func reference(t *testing.T, script []byte) string {
	t.Helper()
	path := os.Getenv("DJNZ51_S51")
	if path == "" {
		path = "s51"
	}
	file := filepath.Join(t.TempDir(), "cases.cmd")
	if err := os.WriteFile(file, script, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-q", "-t", "8052", "-c", "-")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("exec %q\nquit\n", file))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("s51: %v\n%s", err, out[max(0, len(out)-500):])
	}
	return string(out)
}

type outcome struct {
	initial string
	pc      uint16
	ticks   uint64
	iram    [256]byte
	sfr     [128]byte
	xaddr   uint16
	xvalue  byte
}

func oneStep(t *testing.T, script *bytes.Buffer, seed uint64, op byte) outcome {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, uint64(op)))
	next := func() byte { return byte(r.Uint32()) }
	var cpu emu.CPU
	cpu.Reset()
	cpu.PC = uint16(r.IntN(65534))
	for i := range cpu.IRAM {
		cpu.IRAM[i] = next()
	}
	a, b := next(), next()
	if op == 0x84 && b == 0 { // DIV AB leaves A and B undefined for zero.
		b = 1
	}
	psw := next() & 0xfe
	cpu.SetDirect(0x81, byte(2+r.IntN(252)))
	cpu.SetDirect(0x82, next())
	cpu.SetDirect(0x83, next())
	cpu.SetDirect(0xa0, next())
	cpu.SetDirect(0xf0, b)

	// Keep direct operands away from peripheral side effects. Indirect
	// operands still exercise the entire internal RAM and all four banks.
	// SP and PSW alias cases have dedicated CPU tests. In particular s51
	// 0.9.9 pushes the old SP on PUSH SP and allows parity to stay stale
	// after a direct PSW write.
	direct := func() byte {
		if r.IntN(4) == 0 {
			return []byte{0x82, 0x83, 0xf0}[r.IntN(3)]
		}
		return next() & 0x7f
	}
	x, y := next(), next()
	switch op {
	case 0x05, 0x15, 0x25, 0x35, 0x42, 0x43, 0x45, 0x52, 0x53, 0x55, 0x62, 0x63, 0x65, 0x75,
		0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b, 0x8c, 0x8d, 0x8e, 0x8f, 0x95,
		0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xab, 0xac, 0xad, 0xae, 0xaf, 0xb5, 0xc0, 0xc5, 0xd0, 0xd5, 0xe5, 0xf5:
		x = direct()
	case 0x85:
		x, y = direct(), direct()
	case 0x10, 0x20, 0x30, 0x72, 0x82, 0x92, 0xa0, 0xa2, 0xb0, 0xb2, 0xc2, 0xd2:
		if x >= 128 {
			x = []byte{0xe0, 0xf0}[r.IntN(2)] | x&7
		}
	}
	// Uniform samples rarely land on equal operands or a page boundary.
	// Bias one in four rounds toward those cases, retaining random data.
	if seed%4 == 0 {
		switch {
		case op&15 == 1: // AJMP and ACALL cross a 2 KiB boundary.
			cpu.PC = cpu.PC&0xf800 | 0x07fe
		case op == 0x60 || op == 0x70:
			a = 0
		case op == 0xb4:
			x = a
		case op == 0xb5:
			a = cpu.Direct(x)
		case op == 0xb6 || op == 0xb7:
			x = cpu.IRAM[cpu.IRAM[psw&0x18|op&1]]
		case op >= 0xb8 && op <= 0xbf:
			x = cpu.IRAM[psw&0x18|op&7]
		case op == 0xd5:
			cpu.SetDirect(x, 1)
		case op >= 0xd8 && op <= 0xdf:
			cpu.IRAM[psw&0x18|op&7] = 1
		}
	}
	// s51 0.9.9 reads zero if the indexed code address exceeds FFFF
	// and can report a 17-bit JMP target. Keep indexed sums in range
	// here. TestIndexedWrap checks the architectural boundary separately.
	if op == 0x83 && int(cpu.PC)+1+int(a) > 0xffff {
		cpu.PC -= 0x8000
	}
	dp := uint16(cpu.Direct(0x83))<<8 | uint16(cpu.Direct(0x82))
	if (op == 0x93 || op == 0x73) && int(dp)+int(a) > 0xffff {
		dp -= 0x8000
		cpu.SetDirect(0x83, byte(dp>>8))
	}
	psw |= byte(bits.OnesCount8(a) & 1)
	cpu.SetDirect(0xd0, psw)
	cpu.SetDirect(0xe0, a)
	script.WriteString("reset\nset memory iram 0")
	for _, v := range cpu.IRAM {
		fmt.Fprintf(script, " %d", v)
	}
	script.WriteByte('\n')
	for _, addr := range []byte{0x81, 0x82, 0x83, 0xa0, 0xd0, 0xe0, 0xf0} {
		fmt.Fprintf(script, "set memory sfr %d %d\n", addr, cpu.Direct(addr))
	}
	xa := dp
	switch op {
	case 0xe2, 0xe3, 0xf2, 0xf3:
		xa = uint16(cpu.Direct(0xa0))<<8 | uint16(cpu.IRAM[psw&0x18|op&1])
	case 0x83, 0x93:
		at := dp + uint16(a)
		if op == 0x83 {
			at = cpu.PC + 1 + uint16(a)
		}
		cpu.Code[at] = next()
		fmt.Fprintf(script, "set memory rom %d %d\n", at, cpu.Code[at])
	}
	cpu.XRAM[xa] = next()
	fmt.Fprintf(script, "set memory xram %d %d\n", xa, cpu.XRAM[xa])
	cpu.Code[cpu.PC], cpu.Code[cpu.PC+1], cpu.Code[cpu.PC+2] = op, x, y
	fmt.Fprintf(script, "set memory rom %d %d %d %d\npc %d\nstep\n", cpu.PC, op, x, y, cpu.PC)
	fmt.Fprintf(script, "dump /x iram 0 255 32\ndump /x sfr 128 255 32\ndump /x xram %d %d\n", xa, xa)
	desc := fmt.Sprintf("PC=%04X bytes=%02X %02X %02X A=%02X B=%02X PSW=%02X", cpu.PC, op, x, y, a, cpu.Direct(0xf0), psw)
	if err := cpu.Step(); err != nil {
		t.Fatalf("%s: %v", desc, err)
	}
	return outcome{desc, cpu.PC, cpu.Cycles * 12, cpu.IRAM, cpu.SFR, xa, cpu.XRAM[xa]}
}

func (c *outcome) compare(stop string) error {
	var pc uint16
	var ticks uint64
	if _, err := fmt.Sscanf(stop, "0x%x: (109) stepped %d ticks", &pc, &ticks); err != nil {
		return fmt.Errorf("invalid stop: %.120s", stop)
	}
	if c.pc != pc || c.ticks != ticks {
		return fmt.Errorf("Go PC=%04X ticks=%d, s51 PC=%04X ticks=%d", c.pc, c.ticks, pc, ticks)
	}
	dumps := strings.SplitN(stop, "\ndump /x ", 4)
	if len(dumps) != 4 {
		return fmt.Errorf("missing memory dump: %.200s", stop)
	}
	if err := compareDump(dumps[1], "iram", 0, c.iram[:]); err != nil {
		return err
	}
	if err := compareDump(dumps[2], "sfr", 128, c.sfr[:]); err != nil {
		return err
	}
	return compareDump(dumps[3], "xram", int(c.xaddr), []byte{c.xvalue})
}

func compareDump(dump, space string, start int, want []byte) error {
	for len(want) > 0 {
		_, rest, _ := strings.Cut(dump, "\n")
		line, _, _ := strings.Cut(rest, "\n")
		fields := strings.Fields(line)
		n := min(32, len(want))
		if len(fields) < n+1 {
			return fmt.Errorf("short %s dump: %q", space, line)
		}
		addr, err := strconv.ParseUint(fields[0], 0, 16)
		if err != nil || int(addr) != start {
			return fmt.Errorf("bad %s address: %q", space, line)
		}
		for i, v := range want[:n] {
			got, err := strconv.ParseUint(fields[i+1], 16, 8)
			if err != nil {
				return err
			}
			if byte(got) != v {
				return fmt.Errorf("%s[%02X] Go=%02X s51=%02X", space, start+i, v, got)
			}
		}
		start += n
		want = want[n:]
		dump = rest
	}
	return nil
}
