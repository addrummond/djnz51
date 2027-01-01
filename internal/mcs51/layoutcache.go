package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"

	"github.com/addrummond/djnz51/internal/ihex"
)

var layoutBuffers sync.Pool

// A replay must encode every current instruction successfully. Validity of
// fixed operands is independent of order. Addresses, transfer forms and
// overlap are determined by the same inputs for every order in the search.
// Preserve all labels, targets, origins, DB boundaries and transfer forms
// inspected by placement. Other fixed instructions affect every candidate
// solely through the total width of each uninterrupted run. Keep its node
// count too, since the permutation is indexed by node. Only fallthrough
// raw displacements are eligible.
func (a *Asm) layoutKey() (digest, bool) {
	buf, _ := layoutBuffers.Get().([]byte)
	defer func() { layoutBuffers.Put(buf[:0]) }()
	count, width := 0, 0
	flush := func() {
		if count > 0 {
			buf = append(buf, 0xff)
			buf = binary.AppendUvarint(buf, uint64(count))
			buf = binary.AppendUvarint(buf, uint64(width))
			count, width = 0, 0
		}
	}
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.pageBranch || n.longBranch {
			return digest{}, false
		}
		a.nodes[i].ordinal = uint32(i)
		op := n.op
		switch op {
		case opCJNE:
			// Switch dispatch compares A solely to set carry. Both paths
			// continue at the next instruction regardless of placement.
			if n.label == "" && (len(n.args) != 2 || n.args[1] != 0) {
				return digest{}, false
			}
		case opJC, opJNC, opJZ, opJNZ:
			op = opJZ
		case opJB, opJNB:
			op = opJB
		case opDB, opCALL, opJMP:
		default:
			if n.label == "" && n.kind == instructionNode {
				w := n.width()
				if w == 0 || w > 255 {
					return digest{}, false
				}
				count++
				width += w
				continue
			}
		}
		flush()
		buf = append(buf, byte(n.kind))
		buf = binary.AppendVarint(buf, int64(n.org))
		buf = append(buf, byte(op))
		// Promotion can shorten a symbolic DJNZ without changing its
		// opcode or target. A cached size can prune before re-encoding.
		if op == opDJNZ {
			buf = append(buf, boolValue(n.registerDJNZ()))
		}
		buf = binary.AppendUvarint(buf, uint64(len(n.label)))
		buf = append(buf, n.label...)
	}
	flush()
	return sha256.Sum256(buf), true
}

// Routine moves usually preserve long contiguous runs of nodes. Store
// (start, count) pairs and recompute the branch widths on the current code.
// Each new permutation resets widths. Only retryLocal carries them forward.
type savedLayout struct {
	Key     digest
	Runs    []byte
	Retries int
	Size    int
}

func saveLayout(key digest, best pageOrder, retries, size int) savedLayout {
	at := func(i int) *node {
		if best.steps != nil {
			i = int(best.steps[i].index)
		}
		return &best.asm.nodes[i]
	}
	l := savedLayout{Key: key, Retries: retries, Size: size}
	for i := 0; i < len(best.asm.nodes); {
		start := int(at(i).ordinal)
		count := at(i).spanCount()
		j := i + 1
		for j < len(best.asm.nodes) && int(at(j).ordinal) == start+count {
			count += at(j).spanCount()
			j++
		}
		l.Runs = binary.AppendUvarint(l.Runs, uint64(start))
		l.Runs = binary.AppendUvarint(l.Runs, uint64(count))
		i = j
	}
	return l
}

func (l savedLayout) restore(src []node, dst *Asm) bool {
	if l.Retries < 0 || l.Retries > 2 {
		return false
	}
	used := make([]bool, len(src))
	dst.nodes = dst.nodes[:0]
	for data := l.Runs; len(data) > 0; {
		start, n := binary.Uvarint(data)
		if n <= 0 || start >= uint64(len(src)) {
			return false
		}
		data = data[n:]
		count, n := binary.Uvarint(data)
		if n <= 0 || count == 0 || count > uint64(len(src))-start {
			return false
		}
		data = data[n:]
		offset := len(dst.nodes)
		dst.nodes = append(dst.nodes, src[start:start+count]...)
		for j := start; j < start+count; j++ {
			if used[j] {
				return false
			}
			used[j] = true
			v := &dst.nodes[offset+int(j-start)]
			v.longBranch, v.pageBranch = false, false
		}
	}
	return len(dst.nodes) == len(src)
}

func (l savedLayout) replay(a *Asm) (ihex.Image, map[string]int, string, bool) {
	return l.replayOrder(a, nil)
}

func (l savedLayout) replayOrder(a *Asm, cost *pageCost) (ihex.Image, map[string]int, string, bool) {
	buf := a.owner.pagesFor(len(a.nodes))
	defer buf.release()
	if !l.restore(a.nodes, &buf.asm) {
		return nil, nil, "", false
	}
	best := &buf.asm
	var other *pageBuffer
	if l.Retries > 0 {
		other = a.owner.pagesFor(len(a.nodes))
		defer other.release()
	}
	for range l.Retries {
		plan := relaxPlans.Get().(*relaxPlan)
		labels, _, err := best.relaxInto(buf.labels, buf.pcs, 0, plan)
		relaxPlans.Put(plan)
		if err != nil {
			return nil, nil, "", false
		}
		dst := &other.asm
		if best == dst {
			dst = &buf.asm
		}
		best = best.retryLocal(pageSymbols{names: labels, pcs: buf.pcs}, dst)
		if best == nil {
			return nil, nil, "", false
		}
	}
	if cost != nil {
		syms, _, size, err := best.measureLayout(buf, 0, true)
		if err != nil || size != l.Size {
			return nil, nil, "", false
		}
		*cost = pageCost{size, syms.end}
		return nil, nil, "", true
	}
	// Replayed streams include every source marker. Size the published
	// symbol table for all of them, including unreferenced labels.
	nlabels := 0
	for i := range best.nodes {
		if best.nodes[i].kind == labelNode {
			nlabels++
		}
	}
	img, labels, lst, err := best.buildSized(0, nlabels)
	return img, labels, lst, err == nil && len(img) == l.Size
}
