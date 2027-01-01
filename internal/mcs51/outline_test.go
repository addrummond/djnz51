package mcs51

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/sim"
)

func TestOutline(t *testing.T) {
	var a Asm
	a.Emit("MOVDI", 0x81, 0x2f)
	a.Label("main")
	a.Label("ready")
	a.Emit("MOVAD", 0x20)
	a.Jump("CJNE", "body", 3)
	a.Jump("SJMP", "done")
	a.Label("body")
	a.Emit("MOVAD", 0x21)
	for _, name := range []string{"main.1", "main.2", "main.3"} {
		a.Label(name)
		a.Emit("XRLI", 0x5a)
		a.Emit("ADDI", 0x0c)
		a.Emit("MOVDA", 0x23)
		a.Emit("XRL", 0x21)
	}
	a.Emit("MOVDA", 0x22)
	a.Jump("SJMP", "ready")
	a.Label("done")
	a.Jump("SJMP", "done")
	a.Label("@end.main")
	before, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	outline(&a, map[string]bool{"main": true})
	image, labels, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	// Three 8-byte runs become three calls, one copy and a return.
	if len(before)-len(image) != 6 || strings.Count(lst, "LCALL @outline.") != 3 {
		t.Fatal(lst)
	}
	for _, name := range []string{"main.1", "main.2", "main.3"} {
		if image[uint32(labels[name])] != 0x12 {
			t.Fatalf("%s lost its call site", name)
		}
	}
	path := filepath.Join(t.TempDir(), "outline.hex")
	if err := (Output{Image: image}).Write(path); err != nil {
		t.Fatal(err)
	}
	var cmds []sim.Command
	var want []byte
	for _, s := range []byte{0, 1, 127, 255} {
		cmds = append(cmds, sim.Command{Command: 1, Sample: s})
		r := s
		for range 3 {
			r = ((r ^ 0x5a) + 0x0c) ^ s
		}
		want = append(want, r)
	}
	cmds = append(cmds, sim.Command{Command: 3})
	got, err := sim.Run(path, sim.Mailbox{Ready: uint16(labels["ready"]), Done: uint16(labels["done"]), Command: 0x20, Sample: 0x21, Response: 0x22}, cmds)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %v want %v, err %v", got, want, err)
	}
}

func TestOutlinePassBindings(t *testing.T) {
	// Four sites share a branch and its target. At two of the sites
	// a six-byte prefix only pays for itself once it can end in a jump
	// to the first helper.
	var a Asm
	a.Label("f")
	for i := range 4 {
		a.sourceLabel(fmt.Sprintf("f.%d", 2*i))
		if i < 2 {
			a.emit(opMOVAD, 0x23)
			a.emit(opXRLI, 1)
			a.emit(opADDI, 2)
		}
		skip := fmt.Sprintf("f.%d", 2*i+1)
		a.jump(opJZ, skip)
		a.emit(opMOVDA, 0x20)
		a.sourceLabel(skip)
		a.emit(opXRLI, 42)
		a.emit(opADDI, 10)
		a.emit(opMOVDA, 0x21)
		a.emit(opMOVDI, 0x22, 7)
		a.emit(opNOP)
	}
	a.emit(opRET)
	a.Label("@end.f")
	outline(&a, map[string]bool{"f": true})
	_, labels, listing, err := a.Build()
	if err != nil || strings.Count(listing, "LCALL @outline.1.") != 2 ||
		strings.Count(listing, "LCALL @outline.0.") != 2 || strings.Count(listing, "JZ @local.f.") != 1 {
		t.Fatal(err, listing)
	}
	for i := range 4 {
		if labels[fmt.Sprintf("f.%d", 2*i)] != labels[fmt.Sprintf("f.%d", 2*i+1)] {
			t.Fatalf("site %d lost its source marker", i)
		}
	}
}

func TestOutlineBarriers(t *testing.T) {
	for _, op := range []string{"sp", "label", "nop", "push", "call", "ineligible", "break-even", "raw"} {
		t.Run(op, func(t *testing.T) {
			var a Asm
			a.Label("f")
			for _, label := range []string{"left", "right"} {
				a.Label(label)
				a.Emit("MOVDD", 8, 9)
				switch op {
				case "sp":
					a.Emit("MOVAD", 0x81)
				case "label":
					a.Emit("CLR")
					a.Label(label + ".inside")
					a.Emit("CLR")
				case "nop":
					a.Emit("NOP")
					a.Emit("NOP")
				case "push":
					a.Emit("PUSH", 8)
				case "call":
					a.Jump("LCALL", "right")
				case "break-even":
					a.Emit("CLR")
				default:
					a.Emit("MOVAD", 8)
				}
				a.Emit("MOVDD", 10, 11)
			}
			if op == "raw" {
				a.Emit("CJNE", 3, -19)
			}
			a.Label("@end.f")
			before, _, _, err := a.Build()
			if err != nil {
				t.Fatal(err)
			}
			outline(&a, map[string]bool{"f": op != "ineligible"})
			after, _, lst, err := a.Build()
			if err != nil || !equalImage(before, after) {
				t.Fatalf("unexpected rewrite %s %v", lst, err)
			}
		})
	}
}

// Overlapping repeats must not count as independent replacements. Five
// identical two-byte instructions have many matching windows but no pair
// of disjoint eight-byte runs. Eight instructions do have one such pair.
func TestOutlineOverlap(t *testing.T) {
	for _, n := range []int{5, 8} {
		var a Asm
		a.Label("f")
		for range n {
			a.Emit("ADDI", 3)
		}
		a.Emit("RET")
		a.Label("@end.f")
		outline(&a, map[string]bool{"f": true})
		image, _, lst, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		want := 2*n + 1
		if n == 8 {
			want--
		}
		if len(image) != want {
			t.Fatalf("expected %d bytes for %d adds, got %d\n%s", want, n, len(image), lst)
		}
	}
}

func TestOutlineAcrossSourceMarkers(t *testing.T) {
	for _, targeted := range []bool{false, true} {
		var a Asm
		a.Label("work")
		if targeted {
			a.Jump("JZ", "work.1")
		}
		for _, name := range []string{"work.1", "work.2"} {
			a.Emit("MOVDI", 8, 5)
			a.Emit("INCR", 2)
			a.Label(name)
			a.Emit("MOVDI", 9, 7)
			a.Emit("INCR", 3)
		}
		a.Emit("RET")
		a.Label("@end.work")
		outline(&a, map[string]bool{"work": true})
		_, symbols, lst, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		if targeted {
			if strings.Contains(lst, "LCALL") || symbols["work.1"] != 6 {
				t.Fatal(lst)
			}
		} else if symbols["work.1"] != 0 || symbols["work.2"] != 3 || strings.Count(lst, "LCALL") != 2 {
			t.Fatal(lst)
		}
	}
}

func TestOutlinePrefixAcrossLabel(t *testing.T) {
	var a Asm
	a.Label("f")
	for _, target := range []string{"a", "b", "c"} {
		a.Emit("CLR")
		a.Label(target)
		a.Emit("MOVAD", 8)
		a.Emit("INCA")
		a.Emit("MOVDA", 8)
		a.Jump("DJNZR0", target)
	}
	a.Label("@end.f")
	if !new(outlineScratch).run(&a, map[string]bool{"f": true}, 1, 3, false) {
		t.Fatal("missed repeat spanning target")
	}
	_, _, lst, err := a.Build()
	if err != nil || strings.Count(lst, "LCALL") != 3 || strings.Count(lst, "CLR") != 1 {
		t.Fatal(lst, err)
	}
}

func TestOutlineKeepsMarkerOrder(t *testing.T) {
	var a Asm
	a.Label("work")
	for _, pair := range [][2]string{{"work.0", "work.1"}, {"work.2", "work.3"}} {
		a.Label(pair[0])
		a.Emit("MOVDI", 8, 5)
		a.Label(pair[1])
		a.Emit("INCR", 2)
		a.Emit("MOVDI", 9, 7)
		a.Emit("INCR", 3)
	}
	a.Label("work.4")
	a.Label("@end.work")
	a.Label("work.5")
	if !new(outlineScratch).run(&a, map[string]bool{"work": true}, 1, 3, false) {
		t.Fatal("missing shared call")
	}
	for i, want := range []string{"work", "work.0", "work.1", "LCALL", "work.2", "work.3", "LCALL", "work.4", "@end.work", "work.5"} {
		got := a.nodes[i].label
		if a.nodes[i].kind == instructionNode {
			got = a.nodes[i].op.String()
		}
		if got != want {
			t.Fatalf("node %d: got %q, want %q", i, got, want)
		}
	}
}

func TestOutlinePrefixCollision(t *testing.T) {
	// Two equal four-byte halves produce an identical eight-byte hash
	// for every literal. Only the repeated full sequence may move.
	var a Asm
	a.Label("f")
	for _, v := range []int{1, 2, 3, 2, 4, 2} {
		for range 2 {
			a.Emit("MOVDI", 32, v)
			a.Emit("INCR", 2)
		}
		a.Emit("NOP")
	}
	a.Label("@end.f")
	outline(&a, map[string]bool{"f": true})
	_, _, listing, err := a.Build()
	if err != nil || strings.Count(listing, "LCALL") != 3 || strings.Count(listing, "MOVDI") != 8 {
		t.Fatalf("unexpected prefix matches %v\n%s", err, listing)
	}
}

func TestOutlineBucketCollisions(t *testing.T) {
	// Force every signature into the same bucket, including calls to
	// distinct labels with identical encoded addresses.
	b := outlineScratch{groups: make([]uint32, 1), nodes: make([]node, 12), positions: make([]int, 12)}
	for j := range b.positions {
		b.positions[j] = j
	}
	for i, name := range []string{"a", "b", "a", "a", "a", "b"} {
		b.nodes[2*i+1] = node{op: opLCALL, label: name}
	}
	data := []byte("abcdabce")
	for i, offset := range []int{0, 0, 4, 0, 4, 0} {
		b.record(data, offset, 4, 2*i, 2, 2)
	}
	if len(b.candidates) != 3 {
		t.Fatal(b.candidates)
	}
	for i, want := range [][]int{{0, 6}, {2, 10}, {4, 8}} {
		if got := b.candidates[i].sites; !slices.Equal(got, want) {
			t.Fatalf("group %d: got %v, want %v", i, got, want)
		}
	}
}

func TestOutlineInvalidIndex(t *testing.T) {
	eligible := map[string]bool{"f": true}
	var scratch outlineScratch
	for _, invalid := range []func(*Asm){
		func(a *Asm) { a.Label("f") },
		func(a *Asm) { a.Label("") },
		func(a *Asm) { a.Org(-1) },
		func(a *Asm) { a.Org(0xffff); a.Emit("MOVDI", 8, 2) },
		func(a *Asm) { a.Jump("JZ", "missing") },
	} {
		var a Asm
		a.Label("f")
		for range 3 {
			a.Emit("MOVDI", 8, 1)
			a.Emit("MOVDI", 9, 2)
			a.Emit("MOVDI", 10, 3)
		}
		a.Label("@end.f")
		invalid(&a)
		if scratch.run(&a, eligible, 1, 3, false) {
			t.Fatal("outlined invalid input")
		}
		if scratch.nodes != nil || len(scratch.symbols) != 0 {
			t.Fatal("index retained after failure")
		}
		if _, _, _, err := a.Build(); err == nil {
			t.Fatal("missing assembly diagnostic")
		}
	}
}

// Source markers outnumber branch targets in a large inlined function.
// Repeated runs are separated by instructions which cannot be outlined.
func BenchmarkOutlineMarkers(b *testing.B) {
	for _, n := range []int{64, 512} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var program Asm
			program.Label("f")
			for i := range n {
				program.Line(i + 1)
				program.sourceLabel(fmt.Sprintf("f.%d", 2*i))
				program.emit(opMOVAD, 0x24)
				program.emit(opADDI, 5+i%8)
				program.sourceLabel(fmt.Sprintf("f.%d", 2*i+1))
				program.emit(opMOVDA, 0x25)
				program.emit(opMOVDI, 0x26, 1)
				program.emit(opNOP)
			}
			program.emit(opRET)
			program.Label("@end.f")
			eligible := map[string]bool{"f": true}
			var a Asm
			var scratch outlineScratch
			b.ReportAllocs()
			for b.Loop() {
				a.nodes = append(a.nodes[:0], program.nodes...)
				if !scratch.run(&a, eligible, 1, 3, false) {
					b.Fatal("no shared helper")
				}
			}
		})
	}
}
