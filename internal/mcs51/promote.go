package mcs51

import "slices"

// Number of leading operands that name direct addresses or registers.
func directArgs(n node) int { return int(instructions[n.op].direct) }

func frameDestination(n node) int {
	switch n.op {
	case opMOVDD, opMOVDI, opMOVDA, opMOVDR:
		return n.args[0]
	}
	return -1
}

// Use the same encodings as promotion, including coalesced copies
// and the short DJNZ form. Leave the shared operand slices untouched.
func promotionSavings(nodes []node, drop []bool, region []int, x, r int) int {
	gain := 0
	for _, j := range region {
		if drop[j] {
			continue
		}
		n := nodes[j]
		for k, arg := range n.args[:directArgs(n)] {
			if arg != x {
				continue
			}
			var args [2]int
			copy(args[:], n.args)
			args[k] = r
			gain += instrSize(n)
			n.args = args[:len(n.args)]
			shortenRegister(&n)
			if (n.op != opMOVRD && n.op != opMOVDR) || n.args[0] != n.args[1] {
				gain -= instrSize(n)
			}
			break
		}
	}
	return gain
}

// A node has at most two successors. Store the common single
// predecessor inline, allocating an overflow list only at joins.
type moveEdges struct {
	to    [2]int
	count int
	first int
	more  []int
}

// Follow live frame bytes in both directions. A join ties every reaching
// definition to the same register, including definitions on back edges.
// A parameter joins all its callers at function entry. On the second
// pass, consider only caller values that must survive a call.
func (info moveAnalysis) promote(nodes []node, live []byteSet, drop []bool, labels, base map[string]int, across bool, scratch *moveScratch) {
	graph := resizeScratch(&scratch.graph, len(nodes)+1)
	busy := resizeScratch(&scratch.busy, len(nodes))
	callers := map[int][]int{}
	for i := range nodes {
		n := &nodes[i]
		edge := func(j int) {
			g := &graph[i]
			g.to[g.count] = j
			g.count++
			p := &graph[j]
			if p.first == 0 {
				p.first = i + 1
			} else {
				p.more = append(p.more, i)
			}
		}
		switch n.op {
		case opRET, opRETI:
		case opJMP, opLJMP, opSJMP:
			edge(labels[n.label])
		case opJC, opJNC, opJZ, opJNZ, opCJNE, opDJNZR0, opDJNZ:
			edge(labels[n.label])
			edge(i + 1)
		default:
			edge(i + 1)
		}
		busy[i] = byte(live[i][0])
		for _, j := range graph[i].to[:graph[i].count] {
			busy[i] |= byte(live[j][0])
		}
		for _, x := range n.args[:directArgs(*n)] {
			busy[i] |= 1 << x
		}
		switch n.op {
		case opINLINE:
			busy[i] |= byte(n.inline().touched[0])
		case opMOVR0A:
			busy[i] |= 1
		case opMOVR6A, opXCHR6:
			busy[i] |= 64
		case opLCALL, opCALL:
			callers[labels[n.label]] = append(callers[labels[n.label]], i)
			// An argument may share a result register. A value that
			// survives the call must avoid both inputs and results.
			if !across {
				busy[i] = byte(live[i][0])
			}
		}
	}
	// Only calls enter these functions. The preceding end marker is
	// adjacent in the assembly stream but has no fallthrough edge.
	for entry, sites := range callers {
		if across {
			// Argument assignments are fixed. Never walk back into
			// another function while allocating a caller's locals.
			graph[entry].first, graph[entry].more = 0, nil
		} else {
			graph[entry].first, graph[entry].more = sites[0]+1, sites[1:]
		}
	}
	seen := resizeScratch(&scratch.seen, len(nodes))
	clear(seen)
	var region []int
	type candidate struct{ site, gain int }
	var choices []candidate
	pricing := info.ranked && !across
	try := func(i int) {
		n := &nodes[i]
		if drop[i] {
			return
		}
		x := frameDestination(*n)
		if x < 8 || x >= 128 || !info.safe.has(x) || live[i].has(x) || !live[i+1].has(x) || seen[i].has(x) {
			return
		}
		region = append(region[:0], i)
		seen[i].include(x)
		add := func(j int) {
			if !seen[j].has(x) {
				seen[j].include(x)
				region = append(region, j)
			}
		}
		free := byte(0xff)
		var prefer byte
		crosses := false
		for k := 0; k < len(region); k++ {
			j := region[k]
			v := &nodes[j]
			if live[j].has(x) {
				if graph[j].first == 0 {
					free = 0
				} else {
					add(graph[j].first - 1)
				}
				for _, p := range graph[j].more {
					add(p)
				}
			} else if drop[j] || frameDestination(*v) != x {
				free = 0
			}
			for _, s := range graph[j].to[:graph[j].count] {
				if live[s].has(x) {
					add(s)
				}
			}
			if v.op == opLCALL || v.op == opCALL {
				// Only private bytes below the callee frame can survive
				// in a register. Exclude borrowed inputs and any byte
				// the callee reads before defining it.
				to := labels[v.label]
				floor, ok := base[v.label]
				if across {
					crosses = true
					if !ok || x >= floor || info.inputs[v.label].has(x) || !live[j+1].has(x) || live[to].has(x) {
						free = 0
					}
				} else if info.inputs[v.label].has(x) && live[to].has(x) {
					// Even a rejected site must visit the callee and all
					// its other callers. Otherwise seen can hide this site
					// from a later attempt to change the parameter ABI.
					add(to)
					if !ok || x < floor || live[j+1].has(x) {
						free = 0
					}
				} else {
					free = 0
				}
				free &= 0xfc // R0 and R1 are scratch registers.
			}
			mask := busy[j]
			if !drop[j] {
				// Coalesce a dying source or a newly defined destination.
				if v.op == opMOVDR && v.args[0] == x && !live[j+1].has(v.args[1]) {
					mask &^= 1 << v.args[1]
					prefer |= 1 << v.args[1]
				}
				if v.op == opMOVRD && v.args[1] == x && !live[j+1].has(x) && !live[j].has(v.args[0]) {
					mask &^= 1 << v.args[0]
					prefer |= 1 << v.args[0]
				}
				switch v.op {
				case opINLINE:
					if v.inline().reads.has(x) {
						free = 0
					}
				case opANLDI, opORLDI, opXRLDI:
					if v.args[0] == x {
						free = 0
					}
				case opMOVCBIT, opCPLBIT, opCLRBIT, opSETBIT, opMOVBITC:
					if v.args[0] < 128 && 0x20+v.args[0]/8 == x {
						free = 0
					}
				}
			}
			free &^= mask
		}
		if free == 0 || across && !crosses {
			return
		}
		if free&prefer != 0 {
			free &= prefer
		}
		r := 7
		for free&(1<<r) == 0 {
			r--
		}
		if pricing {
			gain := promotionSavings(nodes, drop, region, x, r)
			choices = append(choices, candidate{i, gain})
			return
		}
		for _, j := range region {
			busy[j] |= 1 << r
			// Subsequent copy coalescing must see this register live
			// on exactly the edges that carried the frame byte.
			if live[j].has(x) {
				live[j].include(r)
			}
			if drop[j] {
				continue
			}
			v := &nodes[j]
			if v.op == opLCALL || v.op == opCALL {
				v.callLive |= 1 << r
			}
			// Record the new location once per entry for the next liveness
			// analysis and the optional accumulator convention.
			if callers[j] != nil {
				in := info.inputs[v.label]
				in.exclude(x)
				in.include(r)
				info.inputs[v.label] = in
				fr := info.slots[v.label]
				if fr.incoming == nil {
					fr.incoming = map[int]int{}
					info.slots[v.label] = fr
				}
				fr.incoming[x] = r
			}
			for k, arg := range v.args[:directArgs(*v)] {
				if arg == x {
					v.args = slices.Clone(v.args)
					v.args[k] = r
					shortenRegister(v)
					if (v.op == opMOVRD || v.op == opMOVDR) && v.args[0] == v.args[1] {
						drop[j] = true
					}
				}
			}
		}
	}

	if pricing {
		// Estimate savings independently, then repeat the legality checks
		// with each earlier allocation in force. A live range may cross
		// several callers or contain multiple reaching definitions.
		for i := range nodes {
			try(i)
		}
		slices.SortStableFunc(choices, func(a, b candidate) int { return b.gain - a.gain })
		clear(seen)
		pricing = false
		for _, c := range choices {
			try(c.site)
		}
		return
	}
	if !across {
		// Spend available registers on the marked functions first. Keep
		// the same reaching-definition, liveness and call checks for every byte.
		var promoted []bool
		for i := range nodes {
			n := &nodes[i]
			if n.hotReg {
				if promoted == nil {
					promoted = make([]bool, len(nodes))
				}
				try(i)
				promoted[i] = true
			}
		}
		if len(info.priority) > 0 && promoted == nil {
			promoted = make([]bool, len(nodes))
		}
		if len(info.priority) > 0 {
			for _, name := range info.priority {
				for i := labels[name]; i < labels["@end."+name]; i++ {
					if !promoted[i] {
						try(i)
						promoted[i] = true
					}
				}
			}
		}
		for i := range nodes {
			if promoted == nil || !promoted[i] {
				try(i)
			}
		}
		return
	}
	info.promoteAcrossCalls(nodes, labels, busy, try)
}

// Finish each callee before allocating its callers. Its register mask
// includes new allocations and the masks of all nested calls. Reserve
// even unused ABI bytes because accumulator transfers can restore them.
func (info moveAnalysis) promoteAcrossCalls(nodes []node, labels map[string]int, busy []byte, try func(int)) {
	used := map[string]byte{}
	var visit func(string) byte
	visit = func(name string) byte {
		if mask, ok := used[name]; ok {
			return mask
		}
		start, ok := labels[name]
		end, found := labels["@end."+name]
		if !ok || !found {
			return 255
		}
		used[name] = 255 // Treat an unfinished callee as clobbering all registers.
		for i := start; i < end; i++ {
			n := &nodes[i]
			if n.op == opLCALL || n.op == opCALL {
				busy[i] |= visit(n.label)
			}
		}
		for i := start; i < end; i++ {
			try(i)
		}
		mask := byte(info.inputs[name][0]) | info.results[name]
		for _, b := range busy[start:end] {
			mask |= b
		}
		used[name] = mask
		return mask
	}
	for name := range info.inputs {
		visit(name)
	}
}
