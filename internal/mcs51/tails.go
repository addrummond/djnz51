package mcs51

import (
	"fmt"
	"strings"
	"sync"
)

// A tail call returns to the original caller. Any unreferenced source
// labels between the call and RET stay at the jump, like a fused operation.
func tailCalls(nodes []node, targets map[string]bool) []node {
	out := nodes[:0]
	last := -1
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if n.op == opLCALL {
			j := i + 1
			for j < len(nodes) && nodes[j].kind == labelNode && !targets[nodes[j].label] && !strings.HasPrefix(nodes[j].label, "@") {
				j++
			}
			if j < len(nodes) && nodes[j].op == opRET {
				out = append(out, nodes[i+1:j]...)
				n.op = opJMP
				i = j
				if n.localCode && last > 0 && out[last].label == n.label && shareExit(out, last, nodes[j+1:], targets) {
					continue
				}
				last = len(out)
			}
		}
		out = append(out, n)
	}
	return out
}

type tailKey struct {
	op           opcode
	label, bytes string
	next         int
}

var targetSets = sync.Pool{New: func() any { return make(map[string]bool) }}

func releaseTargets(targets map[string]bool) {
	if len(targets) <= maxPooledNodes {
		clear(targets)
		targetSets.Put(targets)
	}
}

var tailIndexes = sync.Pool{New: func() any { return make(map[tailKey]int) }}

// A suffix ends at RET or an unconditional jump. Matching backwards by
// instruction and successor makes equal suffixes interchangeable even
// across function boundaries. A jump to one consumes no extra stack.
func foldTails(a *Asm, hot hotSet) {
	targets := targetSets.Get().(map[string]bool)
	defer releaseTargets(targets)
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode && n.label != "" {
			targets[n.label] = true
		}
		if n.op == opCJNE && n.label == "" {
			return
		}
	}
	nodes := tailCalls(a.nodes, targets)
	type share struct{ end, dest int }
	first := tailIndexes.Get().(map[tailKey]int)
	defer func() {
		clear(first)
		tailIndexes.Put(first)
	}()
	names := map[int]string{}
	repl := map[int]share{}
	end, size, next := 0, 0, 0
	protected := false
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.kind == labelNode {
			if strings.HasPrefix(n.label, "@end.") && hot.has(strings.TrimPrefix(n.label, "@end.")) {
				protected = true
				end = 0
			}
			if hot.has(n.label) {
				protected = false
			}
			// No external entry may point into a removed suffix.
			if targets[n.label] || strings.HasPrefix(n.label, "@") {
				end = 0
			}
			continue
		}
		if n.localCode {
			end = 0
			continue
		}
		if protected {
			continue
		}
		if n.op == opRET || n.op == opJMP {
			size, next, end = 0, 0, i+1
		}
		if end == 0 {
			continue
		}
		k := tailKey{op: n.op, label: n.label, next: next}
		switch n.op {
		case opRET, opJMP, opLCALL:
		default:
			b := outlineBytes(n)
			if len(b) == 0 {
				end = 0
				continue
			}
			k.op, k.bytes = opNone, string(b)
		}
		size += instrSize(n)
		if j, ok := first[k]; ok {
			next = j
			if size > 3 {
				repl[i] = share{end, j}
				names[j] = fmt.Sprintf("@tail.%d", j)
			}
		} else {
			first[k] = i
			next = i
		}
	}
	out := Asm{nodes: a.takeBuffer(len(nodes) + len(names))}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if name := names[i]; name != "" {
			out.Label(name)
		}
		if r, ok := repl[i]; ok {
			if a.multi {
				mergeSequence(nodes[r.dest:], nodes[i:r.end])
			}
			for _, m := range nodes[i+1 : r.end] {
				if m.kind == labelNode {
					out.nodes = append(out.nodes, m)
				}
			}
			n.op, n.label, n.args = opJMP, names[r.dest], nil
			i = r.end - 1
		}
		out.nodes = append(out.nodes, n)
	}
	a.replaceNodes(out.nodes)
}

// Invert a guard around a tail call so the common path falls through.
// The taken edge can use a nearby jump to the same callee. Only the
// guard may enter this tail, and both jumps must be in the same routine.
func shareExit(out []node, last int, rest []node, targets map[string]bool) bool {
	entry := out[last-1]
	if entry.kind != labelNode || !entry.marker {
		return false
	}
	j := len(out) - 1
	for j > last && out[j].kind == labelNode {
		if targets[out[j].label] || !out[j].marker {
			return false
		}
		j--
	}
	guard := &out[j]
	inv := inverseBranch(guard.op)
	if inv == opNone || guard.inline() != nil {
		return false
	}
	for _, n := range rest {
		if n.kind != labelNode {
			return false
		}
		if n.label != guard.label {
			continue
		}
		// Allow a little room for branch relaxation.
		distance := 0
		for k := j; k >= last; k-- {
			v := &out[k]
			if v.kind == labelNode {
				if strings.HasPrefix(v.label, "@end.") {
					return false
				}
				continue
			}
			distance += v.width()
			if v.kind != instructionNode || distance > 120 {
				return false
			}
		}
		guard.op, guard.label, guard.caseTest = inv, entry.label, false
		targets[entry.label] = true
		return true
	}
	return false
}
