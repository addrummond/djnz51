package mcs51

import "github.com/addrummond/djnz51/internal/ir"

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
	live := make(map[string]blockSet, len(private))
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
			live[i.Name] = make(blockSet, (count+63)/64)
		}
		if live[i.Name].add(b) && i.Op == ir.OpLoad {
			reads[i.Name] = append(reads[i.Name], b)
		}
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
			b := work[len(work)-1]
			work = work[:len(work)-1]
			for _, prev := range preds[b] {
				if occupied.add(prev) {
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
		for j, word := range occupied {
			live[best][j] |= word
		}
		parts[best] = localPart{first: best, size: max(parts[best].size, parts[name].size)}
		parts[name] = localPart{first: best}
	}
	return parts
}

// Blocks are numbered densely. add reports the first visit, including
// the first access to a scalar within its defining block.
type blockSet []uint64

func (s blockSet) add(block int) bool {
	word, bit := block/64, uint64(1)<<(block%64)
	fresh := s[word]&bit == 0
	s[word] |= bit
	return fresh
}

func intersectBlocks(a, b blockSet) bool {
	for k, word := range a {
		if word&b[k] != 0 {
			return true
		}
	}
	return false
}
