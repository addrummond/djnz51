package mcs51

import (
	"fmt"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

// A single spill at the root needs the paths through main. The compiler
// also needs to propagate execution priorities through the whole chain.
func BenchmarkCallLifetimes(b *testing.B) {
	for _, n := range []int{64, 256, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			p := &ir.Program{Funcs: make([]ir.Func, n)}
			p.Funcs[0].Name = "main"
			for i := 1; i < n; i++ {
				name := fmt.Sprint("f", i)
				p.Funcs[i].Name = name
				p.Funcs[i-1].Code = []ir.Inst{{Op: ir.OpCall, Name: name}}
			}
			b.ReportAllocs()
			for b.Loop() {
				v := &lifetime{owner: "main", exposed: true}
				callLifetimes(p).prepare(v)
				if len(v.blocked) != n-1 {
					b.Fatal(len(v.blocked))
				}
			}
		})
	}
}

// Each helper has its own caller. Splicing a helper keeps the caller
// small, isolating the cost of finding and removing the callee.
func BenchmarkInlineCallers(b *testing.B) {
	for _, n := range []int{64, 256, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ret := ir.Inst{Op: ir.OpRet, Dst: -1, X: -1}
			p := &ir.Program{Funcs: []ir.Func{{Name: "main", Ret: ir.Void}}}
			for i := range n {
				caller, helper := fmt.Sprint("caller", i), fmt.Sprint("helper", i)
				call := ir.Inst{Op: ir.OpCall, Dst: -1, Name: caller}
				p.Funcs[0].Code = append(p.Funcs[0].Code, call, call)
				call.Name = helper
				p.Funcs = append(p.Funcs, ir.Func{Name: caller, Ret: ir.Void, Code: []ir.Inst{call, ret}}, ir.Func{Name: helper, Ret: ir.Void, Code: []ir.Inst{ret}})
			}
			p.Funcs[0].Code = append(p.Funcs[0].Code, ret)
			if err := p.Verify(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				q, _ := inlineOnce(p)
				if len(q.Funcs) != n+1 {
					b.Fatal(len(q.Funcs))
				}
			}
		})
	}
}

// A cache miss pays for both fingerprints even when no layout is reusable.
func BenchmarkAssemblyKeys(b *testing.B) {
	var a Asm
	for i := range 512 {
		label := fmt.Sprintf("block%d", i)
		a.Label(label)
		a.emit(opMOVRI, i%8, i%256)
		a.emit(opMOVDI, 32+i%64, i%256)
		a.emit(opMOVAI, i%256)
		a.emit(opADDI, 1)
		a.jump(opJNZ, label)
		a.emit(opRET)
	}
	b.Run("probe", func(b *testing.B) {
		for b.Loop() {
			if _, ok := a.probeKey(nil, Map{}); !ok {
				b.Fatal("probe rejected")
			}
		}
	})
	b.Run("layout", func(b *testing.B) {
		for b.Loop() {
			if _, ok := a.layoutKey(); !ok {
				b.Fatal("layout rejected")
			}
		}
	})
}

// Exercise the largest relaxed branch sequence in the page search.
func BenchmarkEncodeLongBranch(b *testing.B) {
	n := node{op: opCJNER, args: []int{3, 7}, branchForm: branchForm{longBranch: true}}
	var buf instructionBuffer
	b.ReportAllocs()
	for b.Loop() {
		v, err := buf.encodeTarget(n, 0, 0x1234, true)
		if err != nil || len(v) != 8 || v[0] != 0xbb || v[7] != 0x34 {
			b.Fatal(v, err)
		}
	}
}

// Many independent helpers in one caller exercise relocation of the
// original branches and renumbering of the concatenated temporaries.
func BenchmarkInlineSiblings(b *testing.B) {
	for _, n := range []int{64, 256, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ret := ir.Inst{Op: ir.OpRet, Dst: -1, X: -1}
			p := &ir.Program{Funcs: []ir.Func{{Name: "main", Ret: ir.Void}}}
			for i := range n {
				name := fmt.Sprint("helper", i)
				p.Funcs[0].Code = append(p.Funcs[0].Code, ir.Inst{Op: ir.OpCall, Dst: -1, Name: name})
				p.Funcs = append(p.Funcs, ir.Func{Name: name, Ret: ir.Void, Temps: []ir.Type{ir.Uint}, Code: []ir.Inst{{Op: ir.OpConst, Dst: 0, Value: uint64(i)}, ret}})
			}
			p.Funcs[0].Code = append(p.Funcs[0].Code, ret)
			if err := p.Verify(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				q, pcs := inlineOnce(p)
				if len(q.Funcs) != 1 || len(pcs) != n+1 {
					b.Fatal("inlining failed")
				}
			}
		})
	}
}
