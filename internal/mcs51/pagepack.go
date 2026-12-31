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
		if fix := n.fixup(); fix != nil {
			targets[fix.base] |= 1
		}
	}
	dst.nodes = dst.nodes[:0]
	transparent := func(n *node) bool {
		return n.kind == labelNode && !strings.HasPrefix(n.label, "@") &&
			targets[n.label] == 0 && strings.Contains(n.label, ".")
	}
	for i := 0; i < len(a.nodes); {
		start := i
		// Source markers preceding the first instruction of a run
		// have the same address. Never cross a table or routine boundary.
		for i < len(a.nodes) && transparent(&a.nodes[i]) {
			i++
		}
		if i != start && (i == len(a.nodes) || a.nodes[i].kind != instructionNode || a.nodes[i].op == opDB || a.nodes[i].label != "") {
			for j := start; j < i; j++ {
				n := a.nodes[j]
				n.ordinal = uint32(j)
				dst.nodes = append(dst.nodes, n)
			}
			continue
		}
		n := a.nodes[i]
		n.ordinal = uint32(start)
		// The helper scan recognizes tables by a label followed by DB.
		// Leave the first byte of every table visible to that scan.
		table := n.op == opDB
		firstByte := table && (i == 0 || a.nodes[i-1].op != opDB)
		if n.kind == instructionNode && n.label == "" && !firstByte {
			end, width := i+1, n.width()
			for j := i + 1; j < len(a.nodes); j++ {
				v := &a.nodes[j]
				if !table && transparent(v) {
					continue
				}
				if v.kind != instructionNode || v.label != "" || (v.op == opDB) != table {
					break
				}
				width += v.width()
				end = j + 1
			}
			if end > start+1 {
				n = node{op: pageSpan, org: width, ordinal: uint32(start), line: end - start}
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
