package mcs51

import "strings"

// During page search a run of fixed instructions and unreferenced source
// markers has only one observable property, its width. Keep all entry
// points, origins, table boundaries and relocations explicit. The original
// stream has already passed validation and supplies the final encoding.
func (a *Asm) packPages(dst *Asm) {
	targets := borrowLabels()
	defer releaseLabels(targets)
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode && n.label != "" {
			targets[n.label] |= 1
		}
		if n.kind == labelNode && strings.HasPrefix(n.label, "@end.") {
			targets[n.label[5:]] |= 2
		}
		if n.fixup != nil {
			targets[n.fixup.base] |= 1
		}
	}
	dst.nodes = dst.nodes[:0]
	for i := 0; i < len(a.nodes); {
		n := a.nodes[i]
		n.ordinal = uint32(i)
		if n.kind == instructionNode && n.label == "" && n.op != opDB {
			end, width := i+1, n.width()
			for j := i + 1; j < len(a.nodes); j++ {
				v := &a.nodes[j]
				if v.kind == labelNode && !strings.HasPrefix(v.label, "@") && targets[v.label] == 0 && strings.Contains(v.label, ".") {
					continue
				}
				if v.kind != instructionNode || v.label != "" || v.op == opDB {
					break
				}
				width += v.width()
				end = j + 1
			}
			if end > i+1 {
				n = node{op: pageSpan, org: width, ordinal: uint32(i), line: end - i}
			}
			i = end
		} else {
			i++
		}
		dst.nodes = append(dst.nodes, n)
	}
	// The validated seed binds each reference to one definition. Every
	// trial permutes complete nodes, so only the definition's index
	// changes. Large streams use the ordinary string lookup instead.
	if len(dst.nodes) <= 65535 {
		for i := range dst.nodes {
			n := &dst.nodes[i]
			if n.kind == labelNode {
				n.pageEntry = targets[n.label]&2 != 0
				targets[n.label] = i + 1
			}
		}
		for i := range dst.nodes {
			n := &dst.nodes[i]
			if n.label != "" {
				n.symbol = uint16(targets[n.label])
			}
		}
	}
}

// Synthetic nodes exist only in a validated placement trial. Their line
// field stores the number of original nodes represented by this span.

func (n *node) spanCount() int {
	if n.op == pageSpan {
		return n.line
	}
	return 1
}

func (a *Asm) expandPages(src *Asm, dst *Asm) {
	dst.nodes = dst.nodes[:0]
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.op != pageSpan {
			v := *n
			v.symbol = 0
			v.pageEntry = false
			dst.nodes = append(dst.nodes, v)
			continue
		}
		start := int(n.ordinal)
		dst.nodes = append(dst.nodes, src.nodes[start:start+n.spanCount()]...)
	}
}
