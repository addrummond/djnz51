package mcs51

import (
	"fmt"
	"strings"
)

// Counted shift, multiplication and division loops carry their entire
// state in registers and direct slots. Equal relative encodings can use
// the same leaf routine, even when the source labels differ.
func loopKey(body []node, references []int) string {
	local := Asm{nodes: body}
	labels, pcs, err := local.layout()
	if err != nil {
		return ""
	}
	for _, n := range body {
		if n.localCode {
			return ""
		}
		if n.kind == labelNode {
			continue
		}
		if n.label != "" {
			switch n.op {
			case opJC, opJNC, opJNZ, opJZ, opDJNZR0:
			default:
				return ""
			}
			if _, ok := labels[n.label]; !ok {
				return ""
			}
		} else if len(outlineBytes(n)) == 0 {
			return ""
		}
	}
	// External branches must never enter a helper after its LCALL.
	refs := map[string]int{}
	var key []byte
	for i, n := range body {
		if n.kind == labelNode {
			continue
		}
		if n.label != "" {
			refs[n.label]++
		}
		b, err := encodeInstruction(n, pcs[i], labels)
		if err != nil {
			return ""
		}
		key = append(key, b...)
	}
	for _, n := range body {
		if n.kind == labelNode && refs[n.label] != references[n.ordinal] {
			return ""
		}
	}
	return string(key)
}

func shareArithmetic(a *Asm, eligible map[string]bool, labelCount int) {
	if len(eligible) == 0 {
		return
	}
	hasLoop := false
	for i := range a.nodes {
		if a.nodes[i].op == opDJNZR0 {
			hasLoop = true
			break
		}
	}
	if !hasLoop {
		return
	}
	refs := make([]int, labelCount)
	for i := range a.nodes {
		if n := &a.nodes[i]; n.kind == instructionNode && n.label != "" {
			refs[n.ordinal]++
		}
	}
	type site struct {
		start, end int
		key        string
	}
	var sites []site
	type group struct{ count, initial int }
	groups := map[string]group{}
	starts := make([]int, labelCount)
	end := ""
	for j, n := range a.nodes {
		if n.kind == labelNode {
			if eligible[n.label] {
				end = "@end." + n.label
			} else if n.label == end {
				end = ""
			}
			if n.ordinal != 0 {
				starts[n.ordinal] = j + 1
			}
		}
		if end == "" || n.op != opDJNZR0 {
			continue
		}
		start := starts[n.ordinal] - 1
		if start < 0 || len(sites) > 0 && start < sites[len(sites)-1].end {
			continue
		}
		key := loopKey(a.nodes[start:j+1], refs)
		if key != "" {
			g := groups[key]
			// Move the loop counter setup into the helper only if every
			// caller has the same immediate and no intervening label.
			initial := -1
			if start > 0 {
				prev := a.nodes[start-1]
				if prev.op == opMOVRI && prev.args[0] == 0 && prev.fixup() == nil && !prev.localCode {
					initial = prev.args[1]
				}
			}
			if g.count == 0 {
				g.initial = initial
			} else if g.initial != initial {
				g.initial = -1
			}
			g.count++
			groups[key] = g
			sites = append(sites, site{start, j + 1, key})
		}
	}
	var out, helpers Asm
	names := map[string]string{}
	bodies := map[string]int{}
	cursor := 0
	for _, s := range sites {
		g := groups[s.key]
		size := len(s.key)
		if g.initial >= 0 {
			s.start--
			size += 2
		}
		if g.count*(size-3) <= size+1 {
			continue
		}
		if out.nodes == nil {
			// A loop ends with DJNZR0. Its call
			// and optional marker fit in the consumed input.
			out.nodes = a.nodes[:0]
		}
		out.nodes = append(out.nodes, a.nodes[cursor:s.start]...)
		cursor = s.end
		name := names[s.key]
		if name == "" {
			name = fmt.Sprintf("@arith.%d", len(names))
			names[s.key] = name
			helpers.Label(name)
			start := len(helpers.nodes)
			helpers.nodes = append(helpers.nodes, a.nodes[s.start:s.end]...)
			if a.multi {
				bodies[s.key] = start
			}
			helpers.emit(opRET)
		} else if a.multi {
			mergeSequence(helpers.nodes[bodies[s.key]:], a.nodes[s.start:s.end])
		}
		call := a.nodes[s.end-1]
		// Keep each shift site identifiable even when its loop is shared.
		if strings.HasSuffix(call.label, ".right") {
			out.Label(call.label + ".shared")
		}
		call.op, call.label = opLCALL, name
		out.nodes = append(out.nodes, call)
	}
	if cursor != 0 {
		out.nodes = append(out.nodes, a.nodes[cursor:]...)
		a.nodes = append(out.nodes, helpers.nodes...)
	}
}
