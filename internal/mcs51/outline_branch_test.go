package mcs51

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/sim"
)

func TestOutlineBranchTail(t *testing.T) {
	var a Asm
	a.Emit("MOVDI", 0x81, 0x2f)
	a.Label("main")
	a.Label("ready")
	a.Emit("MOVAD", 0x20)
	a.Jump("CJNE", "body", 3)
	a.Jump("SJMP", "done")
	a.Label("body")
	a.Emit("MOVAD", 0x21)
	for _, skip := range []string{"first", "second", "third"} {
		a.Emit("XRLI", 3)
		a.Jump("JZ", skip)
		a.Emit("ADDI", 42)
		a.Label(skip)
		a.Emit("XRLI", 0xaa)
		a.Jump("LCALL", "inc")
	}
	a.Emit("MOVDA", 0x22)
	a.Jump("SJMP", "ready")
	a.Label("done")
	a.Jump("SJMP", "done")
	a.Label("@end.main")
	a.Label("inc")
	a.Emit("ADDI", 1)
	a.Emit("RET")
	a.Label("@end.inc")
	outline(&a, map[string]bool{"main": true})
	img, labels, lst, err := a.Build()
	if err != nil || strings.Count(lst, "LCALL @outline.") != 3 || strings.Count(lst, "SJMP inc") != 1 || strings.Count(lst, " RET") != 1 {
		t.Fatal(err, lst)
	}
	path := filepath.Join(t.TempDir(), "branches.hex")
	if err := (Output{Image: img}).Write(path); err != nil {
		t.Fatal(err)
	}
	var cmds []sim.Command
	var want []byte
	for i := range 256 {
		r := byte(i)
		cmds = append(cmds, sim.Command{Command: 1, Sample: r})
		for range 3 {
			r ^= 3
			if r != 0 {
				r += 42
			}
			r = (r ^ 0xaa) + 1
		}
		want = append(want, r)
	}
	cmds = append(cmds, sim.Command{Command: 3})
	got, err := sim.Run(path, sim.Mailbox{Ready: uint16(labels["ready"]), Done: uint16(labels["done"]), Command: 0x20, Sample: 0x21, Response: 0x22}, cmds)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %v want %v err %v", got, want, err)
	}
}

func TestOutlineExternalEntry(t *testing.T) {
	for _, entry := range []string{"JNZ", "LCALL"} {
		var a Asm
		a.Label("outside")
		a.Jump(entry, "first")
		a.Emit("RET")
		a.Label("f")
		for _, skip := range []string{"first", "second"} {
			a.Emit("MOVAD", 8)
			a.Jump("JZ", skip)
			a.Emit("ADDI", 1)
			a.Label(skip)
			a.Emit("MOVDA", 9)
		}
		a.Emit("RET")
		a.Label("@end.f")
		outline(&a, map[string]bool{"f": true})
		_, _, lst, err := a.Build()
		if err != nil || strings.Contains(lst, "@outline.") {
			t.Fatal(err, lst)
		}
	}
}
