package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func TestSmokeImage(t *testing.T) {
	var a Asm
	a.Org(0)
	a.Jump("LJMP", "start")
	a.Label("start")
	a.Emit("MOVDI", 0x81, 0x2F)
	a.Emit("MOVDI", 0x20, 0)
	a.Label("ready")
	a.Emit("MOVAD", 0x20)
	a.Jump("CJNE", "not_three", 3)
	a.Jump("SJMP", "done")
	a.Label("not_three")
	a.Jump("CJNE", "not_two", 2)
	a.Emit("MOVDI", 0x22, 0)
	a.Jump("SJMP", "ready")
	a.Label("not_two")
	a.Emit("MOVAD", 0x21)
	a.Emit("XRLI", 0x5A)
	a.Emit("MOVDA", 0x22)
	a.Jump("SJMP", "ready")
	a.Label("done")
	a.Jump("SJMP", "done")

	image, symbols, listing, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := ihex.Image{
		0x0000: 0x02, 0x0001: 0x00, 0x0002: 0x03,
		0x0003: 0x75, 0x0004: 0x81, 0x0005: 0x2F,
		0x0006: 0x75, 0x0007: 0x20, 0x0008: 0x00,
		0x0009: 0xE5, 0x000A: 0x20,
		0x000B: 0xB4, 0x000C: 0x03, 0x000D: 0x02,
		0x000E: 0x80, 0x000F: 0x10,
		0x0010: 0xB4, 0x0011: 0x02, 0x0012: 0x05,
		0x0013: 0x75, 0x0014: 0x22, 0x0015: 0x00,
		0x0016: 0x80, 0x0017: 0xF1,
		0x0018: 0xE5, 0x0019: 0x21,
		0x001A: 0x64, 0x001B: 0x5A,
		0x001C: 0xF5, 0x001D: 0x22,
		0x001E: 0x80, 0x001F: 0xE9,
		0x0020: 0x80, 0x0021: 0xFE,
	}
	if !equalImage(image, want) {
		t.Fatalf("image mismatch\ngot:  %#v\nwant: %#v", image, want)
	}
	if symbols["ready"] != 9 || symbols["done"] != 0x20 {
		t.Fatalf("symbols = %#v", symbols)
	}
	if !strings.Contains(listing, "000B  B4 03 02") {
		t.Fatalf("listing missing instruction bytes:\n%s", listing)
	}
}

func equalImage(a, b ihex.Image) bool {
	if len(a) != len(b) {
		return false
	}
	for address, value := range a {
		if b[address] != value {
			return false
		}
	}
	return true
}

func TestConditionalExpansion(t *testing.T) {
	var a Asm
	a.Org(0x100)
	a.Jump("JZ", "far")
	a.Org(0x900)
	a.Label("far")
	a.Emit("RET")
	image, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x70, 0x03, 0x02, 0x09, 0x00}
	for i, b := range want {
		if image[uint32(0x100+i)] != b {
			t.Fatalf("byte %d = %02X, want %02X", i, image[uint32(0x100+i)], b)
		}
	}
}

func TestRelativeBoundaries(t *testing.T) {
	for _, test := range []struct {
		name   string
		target int
		fits   bool
	}{
		{"negative 129", 0x102 - 129, false},
		{"negative 128", 0x102 - 128, true},
		{"positive 127", 0x102 + 127, true},
		{"positive 128", 0x102 + 128, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var a Asm
			a.Org(0x100)
			a.Jump("SJMP", "target")
			a.Org(test.target)
			a.Label("target")
			_, _, _, err := a.Build()
			if (err == nil) != test.fits {
				t.Fatalf("Build error = %v, fits = %v", err, test.fits)
			}
		})
	}
}

func TestCJNEDoesNotExpand(t *testing.T) {
	var a Asm
	a.Org(0)
	a.Jump("CJNE", "far", 1)
	a.Org(0x100)
	a.Label("far")
	a.Emit("RET")
	if _, _, _, err := a.Build(); err == nil {
		t.Fatal("out-of-range CJNE succeeded")
	}
}

func TestInstructionEncoding(t *testing.T) {
	tests := []struct {
		op   string
		args []int
		want []byte
	}{
		{"LCALL", nil, []byte{0x12, 0, 8}},
		{"RET", nil, []byte{0x22}},
		{"CLR", nil, []byte{0xC3}},
		{"MOVDI", []int{0x20, 0xAA}, []byte{0x75, 0x20, 0xAA}},
		{"MOVAD", []int{0x20}, []byte{0xE5, 0x20}},
		{"MOVDA", []int{0x20}, []byte{0xF5, 0x20}},
		{"MOVAI", []int{0xAA}, []byte{0x74, 0xAA}},
		{"MOVDD", []int{0x20, 0x21}, []byte{0x85, 0x21, 0x20}},
		{"ADD", []int{0x20}, []byte{0x25, 0x20}},
		{"ADDC", []int{0x20}, []byte{0x35, 0x20}},
		{"SUBB", []int{0x20}, []byte{0x95, 0x20}},
		{"ORL", []int{0x20}, []byte{0x45, 0x20}},
		{"XRL", []int{0x20}, []byte{0x65, 0x20}},
		{"XRLI", []int{0xAA}, []byte{0x64, 0xAA}},
	}
	for _, test := range tests {
		t.Run(test.op, func(t *testing.T) {
			var a Asm
			a.Org(5)
			if test.op == "LCALL" {
				a.Jump(test.op, "callee")
				a.Label("callee")
				a.Emit("RET")
			} else {
				a.Emit(test.op, test.args...)
			}
			image, _, _, err := a.Build()
			if err != nil {
				t.Fatal(err)
			}
			for i, b := range test.want {
				if image[uint32(5+i)] != b {
					t.Errorf("byte %d = %02X, want %02X", i, image[uint32(5+i)], b)
				}
			}
		})
	}
}

func TestRejectOverlapAndInvalidOperands(t *testing.T) {
	var overlap Asm
	overlap.Org(0)
	overlap.Emit("RET")
	overlap.Org(0)
	overlap.Emit("RET")
	if _, _, _, err := overlap.Build(); err == nil {
		t.Fatal("overlapping code succeeded")
	}
	for _, setup := range []func(*Asm){
		func(a *Asm) { a.Emit("MOVDI", 0x100, 0) },
		func(a *Asm) { a.Emit("NOPE") },
		func(a *Asm) { a.Jump("JZ", "missing") },
		func(a *Asm) { a.Org(0x10000) },
	} {
		var a Asm
		setup(&a)
		if _, _, _, err := a.Build(); err == nil {
			t.Errorf("invalid program succeeded: %#v", a)
		}
	}
}

func TestLabelPastAddressSpace(t *testing.T) {
	var a Asm
	a.Jump("LJMP", "past")
	a.Org(0xffff)
	a.Emit("RET")
	a.Label("past")
	if _, _, _, err := a.Build(); err == nil {
		t.Fatal("one-past label wrapped to reset")
	}
}

func TestRelaxableJMPAndStrictSJMP(t *testing.T) {
	tests := []struct {
		name      string
		target    int
		long      bool
		wantBytes []byte
		listing   string
	}{
		{"short minimum", 0x82, false, []byte{0x80, 0x80}, "SJMP target"},
		{"short maximum", 0x181, false, []byte{0x80, 0x7F}, "SJMP target"},
		{"page positive", 0x200, false, []byte{0x41, 0x00}, "AJMP target"},
		{"long positive", 0x900, true, []byte{0x02, 0x09, 0x00}, "LJMP target"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var a Asm
			a.Org(0x100)
			a.Line(12)
			a.Jump("JMP", "target")
			a.Org(test.target)
			a.Label("target")
			image, _, listing, err := a.Build()
			if err != nil {
				t.Fatal(err)
			}
			for i, b := range test.wantBytes {
				if image[uint32(0x100+i)] != b {
					t.Errorf("byte %d = %02X, want %02X", i, image[uint32(0x100+i)], b)
				}
			}
			if !strings.Contains(listing, test.listing) || !strings.Contains(listing, "L12") {
				t.Errorf("listing does not report actual jump and source line:\n%s", listing)
			}
		})
	}

	var strict Asm
	strict.Org(0)
	strict.Jump("SJMP", "far")
	strict.Org(0x200)
	strict.Label("far")
	if _, _, _, err := strict.Build(); err == nil {
		t.Fatal("out-of-range SJMP succeeded")
	}
}

func TestAdditionalInstructions(t *testing.T) {
	var a Asm
	a.Line(7)
	a.Emit("DEC", 0x20)
	a.Emit("INC", 0x21)
	a.Emit("MOVri", 0, 0xAA)
	a.Emit("MOVri", 7, 0x55)
	a.Emit("CLR a")
	a.Emit("MOV@R0A")
	a.Jump("DJNZR0", "back")
	a.Label("back")
	image, _, listing, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x15, 0x20, 0x05, 0x21, 0x78, 0xAA, 0x7F, 0x55, 0xE4, 0xF6, 0xD8, 0x00}
	for i, b := range want {
		if image[uint32(i)] != b {
			t.Errorf("byte %d = %02X, want %02X", i, image[uint32(i)], b)
		}
	}
	if !strings.Contains(listing, "L7") {
		t.Errorf("listing missing source line:\n%s", listing)
	}
	for _, invalid := range []struct {
		op   string
		args []int
	}{
		{"MOVri", []int{-1, 1}},
		{"MOVri", []int{8, 1}},
		{"MOVri", []int{0, 256}},
		{"DEC", []int{256}},
		{"INC", []int{-1}},
	} {
		var bad Asm
		bad.Emit(invalid.op, invalid.args...)
		if _, _, _, err := bad.Build(); err == nil {
			t.Errorf("%s%v succeeded", invalid.op, invalid.args)
		}
	}
}

func TestDJNZR0StrictRelativeRange(t *testing.T) {
	var a Asm
	a.Org(0)
	a.Jump("DJNZR0", "far")
	a.Org(0x100)
	a.Label("far")
	if _, _, _, err := a.Build(); err == nil {
		t.Fatal("out-of-range DJNZR0 succeeded")
	}
}

func TestPageBranches(t *testing.T) {
	for _, tc := range []struct {
		op         string
		pc, target int
		want       []byte
	}{
		{"CALL", 0x7fd, 0x800, []byte{0x12, 8, 0}},
		{"CALL", 0x7fe, 0xea5, []byte{0xd1, 0xa5}},
		{"CALL", 0x7fe, 0x710, []byte{0x12, 7, 0x10}},
		{"JNC", 0x7fc, 0x923, []byte{0x40, 2, 0x21, 0x23}},
		{"JZ", 0x7fb, 0x923, []byte{0x70, 3, 2, 9, 0x23}},
	} {
		var a Asm
		a.Org(tc.pc)
		a.Jump(tc.op, "target")
		a.Org(tc.target)
		a.Label("target")
		img, _, _, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		for k, b := range tc.want {
			if img[uint32(tc.pc+k)] != b {
				t.Fatalf("%+v: %x", tc, img)
			}
		}
	}
}

func TestCallRechecksPageAfterExpansion(t *testing.T) {
	var a Asm
	a.Org(0x7fb)
	a.Jump("JZ", "far")
	a.Jump("CALL", "back")
	a.Org(0x600)
	a.Label("back")
	a.Org(0xf00)
	a.Label("far")
	img, _, _, err := a.Build()
	if err != nil || img[0x800] != 0x12 {
		t.Fatal(img, err)
	}
}

func TestRelaxRechecksPageAfterGrowth(t *testing.T) {
	var a Asm
	a.Org(0x7fb)
	a.Jump("CALL", "far")
	a.Jump("CALL", "near")
	a.Org(0x700)
	a.Label("near")
	a.Emit("RET")
	a.Org(0x1000)
	a.Label("far")
	a.Emit("RET")
	// The first call expands, moving the second call's return address
	// from 0x7ff to 0x800. Its initial ACALL must then expand too.
	img, _, _, err := a.Build()
	if err != nil || img[0x7fb] != 0x12 || img[0x7fe] != 0x12 {
		t.Fatalf("calls at page boundary: %v, %v", img, err)
	}
}

func TestDecrementBranchRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  int
		want []byte
	}{
		{"near", 127, []byte{0xd5, 0x31, 127}},
		{"far", 128, []byte{0xd5, 0x31, 2, 0x80, 3, 0x02, 0, 136}},
		{"detour", 180, []byte{0xd5, 0x31, 1, 0, 0x01, 185}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a Asm
			a.Jump("DJNZ", "exit", 0x31)
			for j := 0; j < tc.gap; j++ {
				if j == 1 && tc.name == "detour" {
					a.Jump("JMP", "exit")
				}
				a.Emit("NOP")
			}
			a.Label("exit")
			a.Emit("RET")
			img, _, listing, err := a.Build()
			if err != nil {
				t.Fatal(err)
			}
			for j, b := range tc.want {
				if img[uint32(j)] != b {
					t.Fatal(listing)
				}
			}
		})
	}
}

func TestRelaxGrowthAtCodeLimit(t *testing.T) {
	for _, tc := range []struct {
		addr     int
		endLabel bool
		wantErr  string
	}{
		{0xfffd, false, ""},
		{0xfffd, true, "label \"end\" exceeds 8051 code space"},
		{0xfffe, false, "code exceeds 8051 address space"},
	} {
		var a Asm
		a.Org(tc.addr)
		a.Jump("CALL", "far")
		if tc.endLabel {
			a.Label("end")
		}
		a.Org(0)
		a.Label("far")
		a.Emit("RET")
		labels, pcs, size, err := a.measureOrder(nil, 0)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("start %x, end label %t: want %q, got %v", tc.addr, tc.endLabel, tc.wantErr, err)
			}
		} else if err != nil || size != 4 || labels.names["far"] != 0 || pcs[1] != tc.addr {
			t.Fatalf("unexpected layout %v, %v, %d, %v", labels, pcs, size, err)
		}
	}
}
