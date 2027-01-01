package mcs51

import (
	"fmt"
	"sync"
)

type stackState struct{ i, d int }
type stackScratch struct {
	seen []int
	work []stackState
}

var stackBuffers = sync.Pool{New: func() any { return new(stackScratch) }}

// Trace both successors of each branch. A call adds two bytes on the
// callee edge only, and a tail jump inherits the current depth. A loop
// with positive net stack growth eventually exceeds the reservation.
func checkNested(a *Asm, m Map) error {
	labels := borrowLabels()
	defer releaseLabels(labels)
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == labelNode {
			labels[n.label] = i
		}
	}
	buf := stackBuffers.Get().(*stackScratch)
	defer func() {
		if cap(buf.seen) <= maxPooledNodes && cap(buf.work) <= maxPooledNodes {
			stackBuffers.Put(buf)
		}
	}()
	seen := resizeScratch(&buf.seen, len(a.nodes))
	peak := func(root string, initial int) int {
		start, ok := labels[root]
		if !ok {
			return m.Stack + 1
		}
		work := append(buf.work[:0], stackState{start, initial})
		defer func() { buf.work = work[:0] }()
		clear(seen)
		high := initial
		for len(work) > 0 {
			s := work[len(work)-1]
			work = work[:len(work)-1]
			i, d := s.i, s.d
			if i >= len(seen) || d < 0 || d > m.Stack {
				return m.Stack + 1
			}
			if seen[i] > d {
				continue
			}
			seen[i] = d + 1
			high = max(high, d)
			n := &a.nodes[i]
			switch n.op {
			case opRET, opRETI:
				continue
			case opPUSH:
				d++
			case opPOP:
				d--
			case opDB:
				return m.Stack + 1
			case opLCALL, opJMP, opLJMP, opSJMP, opJC, opJNC, opJNZ, opJZ, opCJNE, opDJNZR0, opDJNZ, opCJNEA, opCJNER, opJB, opJNB:
				target, ok := labels[n.label]
				if !ok {
					return m.Stack + 1
				}
				depth := d
				if n.op == opLCALL {
					depth += 2
				}
				work = append(work, stackState{target, depth})
				if n.op == opJMP || n.op == opLJMP || n.op == opSJMP {
					continue
				}
			}
			work = append(work, stackState{i + 1, d})
		}
		return high
	}
	foreground := peak("@start", 0)
	peaks := map[int]int{}
	for _, v := range m.Interrupts {
		name := v.Handler
		if !v.FirmwareManaged {
			name = "@irq." + name
		}
		peaks[v.Priority] = max(peaks[v.Priority], peak(name, 2))
	}
	irq := 0
	for _, depth := range peaks {
		irq += depth
	}
	if foreground+irq > m.Stack {
		return fmt.Errorf("outlined stack needs %d + %d bytes, reserved %d", foreground, irq, m.Stack)
	}
	return nil
}
