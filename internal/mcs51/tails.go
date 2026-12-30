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

var tailIndexes = sync.Pool{New: func() any { return make(map[tailKey]int) }}

// A suffix ends at RET or an unconditional jump. Matching backwards by
// instruction and successor makes equal suffixes interchangeable even
// across function boundaries. A jump to one consumes no extra stack.
func foldTails(a *Asm, hot hotSet) {
	targets := map[string]bool{}
	for _, n := range a.nodes {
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
