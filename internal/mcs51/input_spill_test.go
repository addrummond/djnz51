package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestSpillParameterCopies(t *testing.T) {
	const src = `
	[[djnz51::data]] volatile unsigned char pinned[95];
	[[djnz51::idata]] volatile unsigned char upper[116];
	volatile unsigned result, seed;
	unsigned leaf(unsigned a, unsigned b, unsigned c) {
	  return a + b + c;
	}
	unsigned middle(unsigned a, unsigned b, unsigned c) {
	  unsigned r = leaf(1,2,3);
	  return r + a + b + c;
	}
	unsigned outer(unsigned a, unsigned b, unsigned c) {
	  unsigned r = middle(4,5,6);
	  return r + a + b + c;
	}
	void main(void) {
	  result = outer(seed, 257, 513);
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := emitSearch(p, false, nil, nil, true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var spilled bool
	for name, loc := range out.Map.Locations {
		if strings.HasPrefix(name, "$") && loc.Space == place.XDATA {
			spilled = true
		}
	}
	if !spilled {
		t.Fatal(out.Map.Locations, out.Map.Frames)
	}
	m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
	m.start()
	m.write("seed", 1234)
	m.until("@halt")
	if v := m.read("result"); v != 1234+257+513+21 {
		t.Fatal(v)
	}
}

// Repeated reads and jumps back to a copy both require a stable input.
func TestIncomingSlotLifetime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tail    ir.Inst
		release bool
	}{
		{"single", ir.Inst{Op: ir.OpRet, X: -1}, true},
		{"reread", ir.Inst{Op: ir.OpParam, Dst: 1}, false},
		{"backedge", ir.Inst{Op: ir.OpJmp, Target: 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ir.Func{Params: []ir.Type{ir.Uint}, Temps: []ir.Type{ir.Uint, ir.Uint}, Code: []ir.Inst{
				{Op: ir.OpParam, Dst: 0}, {Op: ir.OpStore, Name: "$f.0.value", X: 0}, tc.tail,
			}}
			_, ends := entryInputs(f, []int{1, 2}, false)
			if (ends[0] == 1) != tc.release {
				t.Fatalf("entry copy ends: %v", ends)
			}
		})
	}
}
