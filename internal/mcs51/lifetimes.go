package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"maps"
)

// frameParts groups private scalars that never occupy the same basic block.
// Instruction selection can forward a direct load to a later use within a
// block, so even a final read occupies the entire block. This also keeps
// all incoming parameter copies at entry in distinct slots.
func frameParts(f ir.Func) map[string]localPart {
	parts := localParts(f)
	if len(f.Locals) < 2 {
		return parts
	}
	private := map[string]bool{}
	for _, l := range f.Locals {
		if !l.Volatile {
			private[l.Name] = true
		}
	}
	for _, o := range f.Objects {
		for _, name := range o.Members {
			delete(private, name)
		}
	}
	start := make([]bool, len(f.Code)+1)
	start[0] = true
	for pc, i := range f.Code {
		if i.Op != ir.OpStore && i.Op != ir.OpLoad {
			delete(private, i.Name)
		}
		switch i.Op {
		case ir.OpJmp, ir.OpJz:
			start[i.Target] = true
			fallthrough
		case ir.OpRet:
			start[pc+1] = true
		}
	}
	if len(private) < 2 {
		return parts
	}

	block := make([]int, len(f.Code))
	count := 0
	for pc := range block {
		if start[pc] {
			count++
		}
		block[pc] = count - 1
	}
	preds := make([][]int, count)
	live := map[string]map[int]bool{}
	reads := map[string][]int{}
	for pc, i := range f.Code {
		b := block[pc]
		if i.Op == ir.OpJmp || i.Op == ir.OpJz {
			dst := block[i.Target]
			preds[dst] = append(preds[dst], b)
		}
		if pc+1 < len(block) && start[pc+1] && i.Op != ir.OpRet && i.Op != ir.OpJmp {
			preds[b+1] = append(preds[b+1], b)
		}
		if !private[i.Name] {
			continue
		}
		if live[i.Name] == nil {
			live[i.Name] = map[int]bool{}
		}
		if !live[i.Name][b] && i.Op == ir.OpLoad {
			reads[i.Name] = append(reads[i.Name], b)
		}
		live[i.Name][b] = true
	}

	var slots []string
	for _, l := range f.Locals {
		name := l.Name
		occupied := live[name]
		if occupied == nil {
			continue
		}
		// Propagate reads through untouched predecessors. A first write
		// kills the incoming value, and first reads are already queued.
		for work := reads[name]; len(work) > 0; {
			b := work[0]
			work = work[1:]
			for _, prev := range preds[b] {
				if !occupied[prev] {
					occupied[prev] = true
					work = append(work, prev)
				}
			}
		}
		best := ""
		for _, slot := range slots {
			if intersectBlocks(occupied, live[slot]) {
				continue
			}
			if best == "" || parts[slot].size > parts[best].size {
				best = slot
			}
			if parts[slot].size >= parts[name].size {
				break
			}
		}
		if best == "" {
			slots = append(slots, name)
			continue
		}
		maps.Copy(live[best], occupied)
		parts[best] = localPart{first: best, size: max(parts[best].size, parts[name].size)}
		parts[name] = localPart{first: best}
	}
	return parts
}

func intersectBlocks(a, b map[int]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}
