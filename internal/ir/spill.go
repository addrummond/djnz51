package ir

import (
	"fmt"
	"slices"
)

// Visit temporary operands, excluding definitions and immediate fields.
func (i *Inst) operands(use func(*int)) {
	switch i.Op {
	case OpCall, OpAsm, OpMetadata:
		for k := range i.Args {
			use(&i.Args[k])
		}
	case OpAStore, OpIndStore, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpEq, OpNe, OpLt, OpGt, OpLe, OpGe:
		use(&i.Y)
		fallthrough
	case OpConv, OpStore, OpJz, OpRet, OpLookup, OpALoad, OpAddr, OpIndLoad, OpRequire:
		if i.X >= 0 {
			use(&i.X)
		}
	}
}

func (i Inst) definesTemp() bool {
	switch i.Op {
	case OpStore, OpAStore, OpIndStore, OpJz, OpJmp, OpRet, OpNop, OpRequire, OpMetadata:
		return false
	}
	return i.Dst >= 0
}

// RepairLifetimes restores block-local temporaries after an expression
// or an inlined call splits a block. Each definition must still precede
// and dominate its uses. Return the old-to-new PC map, or nil for no edits.
// The input slices may be shared with another optimization candidate.
func (f *Func) RepairLifetimes() []int {
	leader := make([]bool, len(f.Code)+1)
	for pc := range f.Code {
		i := &f.Code[pc]
		if i.Op == OpJz || i.Op == OpJmp {
			leader[i.Target] = true
		}
		if i.Op == OpJz || i.Op == OpJmp || i.Op == OpRet {
			leader[pc+1] = true
		}
	}
	def := make([]int, len(f.Temps))
	last := map[int]int{}
	localUse := make([]bool, len(f.Temps))
	start := 0
	for pc := range f.Code {
		i := &f.Code[pc]
		if leader[pc] {
			start = pc
		}
		i.operands(func(v *int) {
			if def[*v] < start {
				last[*v] = pc
			} else {
				localUse[*v] = true
			}
		})
		if i.definesTemp() {
			def[i.Dst] = pc
		}
		// A back edge can revisit a use without re-executing the
		// definition. Keep that slot live through the entire loop.
		if (i.Op == OpJmp || i.Op == OpJz) && i.Target <= pc {
			for id, end := range last {
				if def[id] < i.Target && i.Target <= end {
					last[id] = pc
				}
			}
		}
	}
	if len(last) == 0 {
		return nil
	}
	f.Locals = slices.Clip(f.Locals)
	f.Temps = slices.Clip(f.Temps)
	// Earlier passes may already have spilled values in this function.
	used := make(map[string]bool, len(f.Locals))
	for _, v := range f.Locals {
		used[v.Name] = true
	}
	nextSlot := 0
	type slot struct {
		Global
		until int
	}
	var pool []slot
	spills := map[int]string{}
	var code []Inst
	var pending []Inst
	reloaded := map[int]int{}
	targets := make([]int, len(f.Code))
	start = 0
	for pc, i := range f.Code {
		if leader[pc] {
			start = pc
			clear(reloaded)
		}
		targets[pc] = len(code)
		// Move inexpensive definitions to their consumers when they have
		// no uses left in this block. Never repeat a memory read.
		if (i.Op == OpConst || i.Op == OpParam) && last[i.Dst] != 0 && !localUse[i.Dst] {
			continue
		}
		i.Args = slices.Clone(i.Args)
		i.operands(func(v *int) {
			if def[*v] >= start {
				return
			}
			if id, ok := reloaded[*v]; ok {
				*v = id
				return
			}
			load := f.Code[def[*v]]
			if name := spills[*v]; name != "" {
				load = Inst{Op: OpLoad, Name: name, Line: i.Line, Origin: i.Origin}
			}
			load.Dst = len(f.Temps)
			f.Temps = append(f.Temps, f.Temps[*v])
			code = append(code, load)
			reloaded[*v] = load.Dst
			*v = load.Dst
		})
		code = append(code, i)
		// Inline assembly and its output definitions must stay adjacent.
		moreOutputs := i.Op == OpAsmOut && pc+1 < len(f.Code) && f.Code[pc+1].Op == OpAsmOut
		if !moreOutputs && len(pending) > 0 {
			code = append(code, pending...)
			pending = pending[:0]
		}
		// Constants and immutable parameter reads can be repeated directly.
		if !i.definesTemp() || i.Op == OpConst || i.Op == OpParam || last[i.Dst] == 0 {
			continue
		}
		typ := f.Temps[i.Dst]
		k := 0
		for k < len(pool) && (pool[k].Type != typ || pool[k].until >= pc) {
			k++
		}
		if k == len(pool) {
			name := fmt.Sprintf("@spill.%s.%d", f.Name, nextSlot)
			for used[name] {
				nextSlot++
				name = fmt.Sprintf("@spill.%s.%d", f.Name, nextSlot)
			}
			nextSlot++
			l := Global{Name: name, Type: typ}
			pool = append(pool, slot{Global: l})
			f.Locals = append(f.Locals, l)
		}
		pool[k].until = last[i.Dst]
		name := pool[k].Name
		spills[i.Dst] = name
		save := Inst{Op: OpStore, Name: name, X: i.Dst, Line: i.Line, Origin: i.Origin}
		if moreOutputs {
			pending = append(pending, save)
		} else {
			code = append(code, save)
		}
	}
	for k, i := range code {
		if i.Op == OpJz || i.Op == OpJmp {
			code[k].Target = targets[i.Target]
		}
	}
	f.Code = code
	return targets
}
