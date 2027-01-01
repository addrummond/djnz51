package mcs51

import (
	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/ir"
)

type inlineCode struct {
	reads, touched byteSet
	data           []byte
	ends           []int
}

// Staging uses frame slots so inputs and results cannot form register
// copy cycles, even after inlining or a change of calling convention.
func emitAssembly(a *Asm, i ir.Inst, results []ir.Inst, scratch int, slot func(int) int) {
	block := i.Assembly()
	if i.Atomic != nil {
		block = atomicBlock(i)
	}
	direct := func(v asm51.Binding) int {
		switch v.Kind {
		case "d":
			return scratch + v.Index
		case "b":
			return 0xf0
		}
		return v.Index
	}
	code := &inlineCode{}
	for _, r := range block.Registers {
		code.touched.include(r)
	}
	// Set bits before carry, and carry before A. Bit transfers use both.
	for _, kind := range []string{"r", "p", "b", "d", "bit", "c", "a"} {
		for _, v := range block.Bindings {
			if v.Input < 0 || v.Kind != kind {
				continue
			}
			src := slot(i.Args[v.Input])
			switch kind {
			case "a":
				code.reads.include(acc)
			case "bit":
				code.reads.include(0xf0)
			case "c": // Carry liveness is tracked separately.
			default:
				code.reads.include(direct(v))
			}
			switch kind {
			case "bit", "c":
				a.emit(opMOVAD, src)
				a.emit(opMOVCBIT, acc)
				if kind == "bit" {
					a.emit(opMOVBITC, 0xf0+v.Index)
				}
			case "a":
				a.emit(opMOVAD, src)
			default:
				a.emit(opMOVDD, direct(v), src)
			}
		}
	}
	// One opaque node keeps branch displacements and instruction timing
	// invariant during relaxation, outlining and peephole optimization.
	for _, row := range block.Rows {
		start := len(code.data)
		code.data = append(code.data, row.Bytes...)
		for _, off := range row.Direct {
			code.data[start+off] += byte(scratch)
		}
		code.ends = append(code.ends, len(code.data))
	}
	a.emit(opINLINE)
	a.nodes[len(a.nodes)-1].extra = &nodeExtra{inline: code}
	for _, kind := range []string{"a", "c", "bit", "r", "p", "b", "d"} {
		for _, v := range block.Bindings {
			if v.Output < 0 || v.Kind != kind {
				continue
			}
			dst := slot(results[v.Output].Dst)
			switch kind {
			case "bit", "c":
				if kind == "bit" {
					a.emit(opMOVCBIT, 0xf0+v.Index)
				}
				a.emit(opCLR_A)
				a.emit(opRLC)
				a.emit(opMOVDA, dst)
			case "a":
				a.emit(opMOVDA, dst)
			default:
				a.emit(opMOVDD, dst, direct(v))
			}
		}
	}
}
