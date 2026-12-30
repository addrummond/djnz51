// Command seqsearch finds shorter straight-line 8051 sequences by comparing
// complete truth tables over A and carry. No instruction reads AC or OV.
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/emu"
)

// Bit 8 is carry. R0, when enabled, holds the original A throughout.
type table [512]uint16

type instruction struct {
	code  string
	steps []table
}

func makeInstruction(code string, register bool) instruction {
	var cpu emu.CPU
	copy(cpu.Code[:], code)
	count := 1
	if register {
		count = 256
	}
	op := instruction{code, make([]table, count)}
	for r := range op.steps {
		cpu.IRAM[0] = byte(r)
		for i := range 512 {
			cpu.PC = 0
			cpu.SetDirect(0xe0, byte(i))
			cpu.SetDirect(0xd0, byte(i>>1)&128)
			if err := cpu.Step(); err != nil {
				panic(err)
			}
			op.steps[r][i] = uint16(cpu.Direct(0xe0)) | uint16(cpu.Direct(0xd0)&128)<<1
		}
	}
	return op
}

func vocabulary(reg bool) []instruction {
	var ops []instruction
	for _, b := range []byte{0x04, 0x14, 0xf4, 0x23, 0x03, 0xc4, 0x33, 0x13, 0xc3, 0xd3, 0xb3, 0xe4} {
		ops = append(ops, makeInstruction(string([]byte{b}), false))
	}
	if reg {
		for _, b := range []byte{0xe8, 0x28, 0x38, 0x98, 0x58, 0x48, 0x68} {
			ops = append(ops, makeInstruction(string([]byte{b}), true))
		}
	}
	for _, b := range []byte{0x25, 0x35, 0x95} {
		ops = append(ops, makeInstruction(string([]byte{b, 0xe0}), false))
	}
	for _, b := range []byte{0x24, 0x34, 0x94, 0x54, 0x44, 0x64, 0x74} {
		for _, k := range []byte{0, 1, 2, 4, 8, 15, 16, 32, 64, 127, 128, 240, 254, 255} {
			ops = append(ops, makeInstruction(string([]byte{b, k}), false))
		}
	}
	return ops
}

func identity() (t table) {
	for i := range t {
		t[i] = uint16(i)
	}
	return
}

func (op instruction) apply(in *table) (out table) {
	if len(op.steps) == 1 {
		for i, v := range in {
			out[i] = op.steps[0][v]
		}
	} else {
		for i, v := range in {
			out[i] = op.steps[byte(i)][v]
		}
	}
	return
}

func evaluate(code string, ops []instruction) (table, error) {
	t := identity()
	for len(code) > 0 {
		switch code[0] {
		case 0x24, 0x34, 0x94, 0x54, 0x44, 0x64, 0x74:
			if len(code) < 2 {
				return table{}, fmt.Errorf("missing immediate")
			}
			t = makeInstruction(code[:2], false).apply(&t)
			code = code[2:]
			continue
		}
		found := false
		for _, op := range ops {
			if strings.HasPrefix(code, op.code) {
				t = op.apply(&t)
				code = code[len(op.code):]
				found = true
				break
			}
		}
		if !found {
			return table{}, fmt.Errorf("unsupported opcode or operand at %02X", code[0])
		}
	}
	return t, nil
}

func project(t table, mask uint16) table {
	for i := range t {
		t[i] &= mask
	}
	return t
}

// Only complete A/C equivalence permits pruning a prefix. The requested
// output mask applies at the end, since a suffix can read either value.
func search(ops []instruction, limit int, mask uint16, want map[table][]string, emit func(string, string)) {
	enumerate(ops, limit, identity(), instruction.apply, func(t table, code string) bool {
		key := project(t, mask)
		for _, orig := range want[key] {
			if len(code) < len(orig) {
				emit(orig, code)
			}
		}
		delete(want, key)
		return len(want) == 0
	})
}

func enumerate[T comparable](ops []instruction, limit int, root T, apply func(instruction, *T) T, match func(T, string) bool) {
	type prefix struct {
		state T
		code  string
	}
	levels := make([][]prefix, limit+1)
	levels[0] = []prefix{{root, ""}}
	seen := map[T]bool{root: true}
	if match(root, "") {
		return
	}
	for cost := 1; cost <= limit; cost++ {
		for _, op := range ops {
			prev := cost - len(op.code)
			if prev < 0 {
				continue
			}
			for i := range levels[prev] {
				p := &levels[prev][i]
				t := apply(op, &p.state)
				code := p.code + op.code
				if match(t, code) {
					return
				}
				if cost < limit && !seen[t] {
					seen[t] = true
					levels[cost] = append(levels[cost], prefix{t, code})
				}
			}
		}
	}
}

func format(code string) string {
	var parts []string
	for len(code) > 0 {
		op, n, _ := asm51.Decode(0, []byte(code))
		if n == 0 {
			panic("missing decoder")
		}
		parts = append(parts, op)
		code = code[n:]
	}
	return strings.Join(parts, " / ")
}

func main() {
	limit := flag.Int("bytes", 3, "maximum replacement size (0 to 5)")
	listing := flag.String("listing", "", "scan a compiler .lst for pair inputs")
	pair := flag.Bool("pair", false, "independent writable R0, preserved as an output unless -scratch")
	scratch := flag.Bool("scratch", false, "ignore final R0 in pair mode")
	reg := flag.Bool("copy", false, "R0 holds a copy of A on entry")
	live := flag.String("live", "a", "observable outputs: a, c, ac (A and carry)")
	flag.Parse()
	mask := map[string]uint16{"a": 255, "c": 256, "ac": 511}[*live]
	if mask == 0 || *limit < 0 || *limit > 5 {
		flag.Usage()
		log.Fatal("invalid live outputs or byte limit")
	}
	if *listing != "" {
		*pair = true
	}
	if *pair && *reg || *scratch && !*pair {
		log.Fatal("-pair excludes -copy. -scratch requires -pair")
	}
	emit := func(a, b string) { fmt.Printf("%d -> %d  %s  =>  %s\n", len(a), len(b), format(a), format(b)) }
	var inputs []string
	if *listing != "" {
		f, err := os.Open(*listing)
		if err != nil {
			log.Fatal(err)
		}
		inputs, err = windows(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}
	for _, arg := range flag.Args() {
		data, err := hex.DecodeString(arg)
		if err != nil {
			log.Fatal(err)
		}
		inputs = append(inputs, string(data))
	}
	if *pair {
		if len(inputs) == 0 {
			log.Fatal("no pair inputs")
		}
		outputs := uint32(mask)
		if !*scratch {
			outputs |= registerMask
		}
		if err := searchPairs(inputs, *limit, outputs, emit); err != nil {
			log.Fatal(err)
		}
		return
	}
	ops := vocabulary(*reg)
	want := map[table][]string{}
	add := func(code string) {
		t, err := evaluate(code, ops)
		if err != nil {
			log.Fatal(err)
		}
		k := project(t, mask)
		want[k] = append(want[k], code)
	}
	if len(inputs) == 0 {
		for k := range 256 {
			add(string([]byte{0x95, 0xe0, 0x54, byte(k)}))
		}
	}
	for _, code := range inputs {
		add(code)
	}
	search(ops, *limit, mask, want, emit)
}
