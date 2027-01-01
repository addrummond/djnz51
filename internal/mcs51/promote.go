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

// Fallthrough has an implicit source and destination. A node can
// supply at most one additional incoming edge, either a branch or a
// call. Chain those edges through their source nodes, using one-based
// indices so a zeroed graph needs no initialization.
type moveEdges struct {
	branch, first, next uint32
	falls, entry        bool
}

// Follow live frame bytes in both directions. A join ties every reaching
// definition to the same register, including definitions on back edges.
// A parameter joins all its callers at function entry. On the second
// pass, consider only caller values that must survive a call.
func (info moveAnalysis) promote(nodes []node, live []byteSet, drop []bool, positions []int, labels, base map[string]int, across bool, scratch *moveScratch) {
	graph := resizeScratch(&scratch.graph, len(nodes)+1)
	busy := resizeScratch(&scratch.busy, len(nodes))
	// A cross-call promotion must be live on return from at least one call.
	// Exclude other frame bytes before tracing their reaching definitions.
	eligible := info.safe
	var survivors byteSet
	for i := range nodes {
		n := &nodes[i]
		g := &graph[i]
		g.falls = true
		switch n.op {
		case opRET, opRETI:
			g.falls = false
		case opJMP, opLJMP, opSJMP:
			g.falls = false
			fallthrough
		case opJC, opJNC, opJZ, opJNZ, opJB, opJNB, opCJNE, opDJNZR0, opDJNZ:
			j := positions[n.ordinal]
			g.branch = uint32(j + 1)
			if !graph[j].entry {
				g.next = graph[j].first
				graph[j].first = uint32(i + 1)
			}
		case opLCALL, opCALL:
			// An entry has no fallthrough from the preceding function.
			// Keep only incoming calls, and only while allocating
			// arguments. The second pass must stay in the caller.
			entry := &graph[positions[n.ordinal]]
			if !entry.entry {
				entry.entry = true
				entry.first = 0
			}
			if across {
				survivors = survivors.union(live[i+1])
			} else {
				g.next = entry.first
				entry.first = uint32(i + 1)
			}
		}
		busy[i] = byte(live[i][0])
		if g.falls {
			busy[i] |= byte(live[i+1][0])
		}
		if g.branch != 0 {
			busy[i] |= byte(live[g.branch-1][0])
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
			// An argument may share a result register. A value that
			// survives the call must avoid both inputs and results.
			if !across {
				busy[i] = byte(live[i][0])
			}
		}
	}
	if across {
		eligible[0] &= survivors[0] &^ 255
		eligible[1] &= survivors[1]
		if eligible[0]|eligible[1] == 0 {
			return
		}
	}
	seen := resizeScratch(&scratch.seen, len(nodes))
	clear(seen)
	region := scratch.region[:0]
	defer func() { scratch.region = region[:0] }()
	type candidate struct{ site, gain int }
	var choices []candidate
	pricing := info.ranked && !across
	try := func(i int) {
		n := &nodes[i]
		if drop[i] {
			return
		}
		x := frameDestination(*n)
		if x < 8 || x >= 128 || !eligible.has(x) || live[i].has(x) || !live[i+1].has(x) || seen[i][x/64]&(1<<(x%64)) != 0 {
			return
		}
		region = append(region[:0], i)
		word, bit := x/64, uint64(1)<<(x%64)
		seen[i][word] |= bit
		add := func(j int) {
			if seen[j][word]&bit == 0 {
				seen[j][word] |= bit
				region = append(region, j)
			}
		}
		free := byte(0xff)
		var prefer byte
		crosses := false
		for k := 0; k < len(region); k++ {
			j := region[k]
			v := &nodes[j]
			g := &graph[j]
			if live[j].has(x) {
				if j > 0 && !g.entry && graph[j-1].falls {
					add(j - 1)
				} else if g.first == 0 {
					free = 0
				}
				for link := g.first; link != 0; link = graph[link-1].next {
					add(int(link) - 1)
				}
			} else if drop[j] || frameDestination(*v) != x {
				free = 0
			}
			if g.branch != 0 && live[g.branch-1].has(x) {
				add(int(g.branch) - 1)
			}
			if g.falls && live[j+1].has(x) {
				add(j + 1)
			}
			if v.op == opLCALL || v.op == opCALL {
				// Only private bytes below the callee frame can survive
				// in a register. Exclude borrowed inputs and any byte
				// the callee reads before defining it.
				to := positions[v.ordinal]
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
			// Keep walking the component to mark every definition seen.
			if free == 0 {
				continue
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
			if graph[j].entry {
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
