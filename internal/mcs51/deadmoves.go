package mcs51

import (
	"sync"

	"github.com/addrummond/djnz51/internal/ir"
)

// One bit per direct address, including register bank zero and ACC.
type byteSet [4]uint64

func (s *byteSet) include(i int) { s[i/64] |= 1 << (i % 64) }
func (s *byteSet) exclude(i int) { s[i/64] &^= 1 << (i % 64) }
func (s byteSet) has(i int) bool { return s[i/64]&(1<<(i%64)) != 0 }
func (s byteSet) union(other byteSet) byteSet {
	for j := range s {
		s[j] |= other[j]
	}
	return s
}

const acc = 0xe0

// Keep names and widths across placements. The same load can read a
// borrowed input in one candidate and a private frame byte in another.
type registerFacts struct {
	loads, excluded []registerRange
}
type registerRange struct {
	name string
	size int
}

func summarizeRegisters(f ir.Func) registerFacts {
	var facts registerFacts
	var parts map[string]localPart
	exclude := func(name string) {
		if parts == nil {
			parts = localParts(f)
		}
		if size := parts[name].size; size != 0 {
			facts.excluded = append(facts.excluded, registerRange{name, size})
		}
	}
	for _, l := range f.Locals {
		if l.Volatile {
			exclude(l.Name)
		}
	}
	for _, obj := range f.Objects {
		facts.excluded = append(facts.excluded, registerRange{obj.Members[0], obj.Size})
	}
	for _, i := range f.Code {
		switch i.Op {
		case ir.OpAddr:
			exclude(i.Name)
		case ir.OpLoad:
			facts.loads = append(facts.loads, registerRange{i.Name, width(f.Temps[i.Dst])})
		}
	}
	return facts
}

// Frame addresses may overlap between functions. Exclude a byte if
// any activation uses it for volatile or indirect accesses. Scheduling
// needs only this mask. Promotion also requests the live inputs per call.
func registerInputs(p *ir.Program, m Map, facts []*functionFacts, slots map[string]frame, inputs map[string]byteSet) byteSet {
	safe := byteSet{255} // Register bank zero.
	safe.include(acc)
	for j := m.Placement.DirectEnd; j < 128; j++ {
		safe.include(j)
	}
	// Timer interrupts read scheduler state asynchronously, including
	// before the first foreground call. These bytes are outside C frames.
	if s := m.Scheduler; s != nil {
		safe.exclude(s.Remaining)
		safe.exclude(s.Busy)
	}

	for j, f := range p.Funcs {
		var regs registerFacts
		if facts != nil {
			regs = facts[j].registers
		} else {
			regs = summarizeRegisters(f)
		}
		for _, x := range regs.excluded {
			addr := m.Data[x.name]
			for k := range x.size {
				safe.exclude(addr + k)
			}
		}
		if inputs == nil {
			continue
		}
		var borrowed byteSet
		base := m.FrameBase[f.Name]
		for _, x := range regs.loads {
			if addr, ok := m.Data[x.name]; ok && addr >= m.Placement.DirectEnd && addr < base {
				for k := range x.size {
					borrowed.include(addr + k)
				}
			}
		}
		if slots != nil {
			for j, t := range f.Params {
				addr := argReg(j)
				if j >= registerArgs || !t.IsByte() {
					addr = slots[f.Name].params[j]
				}
				for k := range width(t) {
					borrowed.include(addr + k)
				}
			}
		}
		inputs[f.Name] = borrowed
	}
	return safe
}

// Use values already available in registers, then discard unobserved
// copies. Solve liveness before outlining while calls still use the C ABI.
func reduceMoves(a *Asm, p *ir.Program, m Map) {
	reduceFrameMoves(a, p, m, nil)
}

// With frame assignments, a call consumes only its actual argument
// locations and any borrowed bytes in its callers.
func reduceFrameMoves(a *Asm, p *ir.Program, m Map, slots map[string]frame) {
	if reduceWithFacts(a, p, m, slots, nil, false, &registerContext{}) {
		forwardRegisters(a)
	}
}

// One placement owns the input masks for its register cache key, move
// analysis and scheduling. Promotion updates only this trial's call inputs.
type registerContext struct {
	results map[string]byte
	safe    byteSet
	inputs  map[string]byteSet
}

func (c *registerContext) bind(p *ir.Program, m Map, facts []*functionFacts, slots map[string]frame) {
	if c.inputs == nil {
		c.inputs = make(map[string]byteSet, len(p.Funcs))
		c.safe = registerInputs(p, m, facts, slots, c.inputs)
	}
}

// Report whether the last promotion needs a forwarding pass. The cleanup
// cache can skip that pass together with the final peephole sweeps.
func reduceWithFacts(a *Asm, p *ir.Program, m Map, slots map[string]frame, facts []*functionFacts, ranked bool, context *registerContext) bool {
	if a.refs != nil {
		if a.refs.rawCJNE {
			return false
		}
	} else {
		for i := range a.nodes {
			n := &a.nodes[i]
			if n.op == opCJNE && n.label == "" {
				return false
			}
		}
	}
	// Reads from a caller frame keep borrowed arguments live at the
	// call, including the original loads of a forwarding function.
	context.bind(p, m, facts, slots)
	safe, inputs := context.safe, context.inputs
	// RET consumes only the registers in the enclosing function’s result.
	// Outside C functions, conservatively preserve all four result bytes.
	results := make(map[string]byte, 2*len(p.Funcs))
	for _, f := range p.Funcs {
		results[f.Name] = ((1 << width(f.Ret)) - 1) << resultReg(f.Ret)
		results["@end."+f.Name] = 0xf0
	}
	context.results = results
	chainCases(a, safe)
	peephole(a)
	var priority hotSet
	for _, f := range p.Funcs {
		if f.AccessWeight > 1 {
			priority = append(priority, f.Name)
		}
	}
	analysis := moveAnalysis{ranked: ranked, priority: priority, inputs: inputs, results: results, safe: safe, slots: slots}
	analysis.reduce(a, m, false)
	if slots != nil {
		// Forwarding and shared clears create new equal values. Recompute
		// liveness before allocating registers that survive calls.
		analysis.reduce(a, m, true)
	}
	return slots != nil
}

type moveAnalysis struct {
	ranked   bool
	priority hotSet
	inputs   map[string]byteSet
	results  map[string]byte
	safe     byteSet
	slots    map[string]frame
}

// A reduction owns this scratch through promotion and compaction.
// Nothing here references the assembly or the returned program.
type moveScratch struct {
	live   []byteSet
	seen   [][2]uint64 // Only addresses below 128 can be promoted.
	region []int
	drop   []bool
	busy   []byte
	graph  []moveEdges
}

var moveBuffers = sync.Pool{New: func() any { return new(moveScratch) }}

func (b *moveScratch) release() {
	if cap(b.live) > 32768 {
		return
	}
	clear(b.graph)
	moveBuffers.Put(b)
}

func (info moveAnalysis) reduce(a *Asm, m Map, across bool) {
	if a.refs == nil {
		a.refs = bindRegisterLabels(a.nodes)
		defer func() { a.refs.release(); a.refs = nil }()
	}
	reuseCopies(a, info.safe)
	// Compaction moves definitions but preserves the numeric branch IDs.
	// Only promotion in function order needs entry and end names.
	positions := a.refs.positions
	clear(positions)
	var labels map[string]int
	if info.slots != nil && (across || len(info.priority) > 0) {
		labels = borrowLabels()
		defer releaseLabels(labels)
	}
	out := a.nodes[:0]
	scratch := a.owner.borrowMoves()
	defer a.owner.recycleMoves(scratch)
	// Only return nodes read this mask. Promotion overwrites the same
	// bytes with register occupancy after liveness converges.
	returns := resizeScratch(&scratch.busy, len(a.nodes))
	mask := byte(0xf0)
	for i := range a.nodes {
		n := &a.nodes[i]
		switch n.op {
		case opXRLI, opORLI:
			if n.args[0] == 0 {
				continue
			}
		case opANLI:
			if n.args[0] == 255 {
				continue
			}
			if n.args[0] == 0 {
				n.op = opCLR_A
				n.args = nil
			}
		}
		if n.kind == labelNode && !n.marker {
			if n.ordinal != 0 {
				positions[n.ordinal] = len(out)
			}
			if labels != nil {
				labels[n.label] = len(out)
			}
			if r, ok := info.results[n.label]; ok {
				mask = r
			}
		} else if n.op == opRET {
			returns[len(out)] = mask
		}
		out = retainNode(out, a.nodes, i)
	}
	a.nodes = out
	live := resizeScratch(&scratch.live, len(out)+1)
	clear(live)
	drop := resizeScratch(&scratch.drop, len(out))
	clear(drop)
	solveLive(live, func(e branchEdge) bool { return live[e.from].union(live[e.to]) != live[e.from] }, func(j int) (byteSet, int) {
		n := &out[j]
		target := -1
		v := live[j+1]
		if n.kind != instructionNode {
			return v, -1
		}
		switch n.op {
		case opRET:
			v = byteSet{uint64(returns[j])}
		case opCALL, opLCALL:
			if n.preservesRegisters {
				return v, -1
			}
			if info.slots != nil {
				v[0] &^= 255
				v.exclude(acc)
			}
			v = v.union(info.inputs[n.label])
		case opJMP, opLJMP, opSJMP:
			target = positions[n.ordinal]
			v = live[target]
		case opJC, opJNC, opJZ, opJNZ, opJB, opJNB, opDJNZR0, opDJNZ, opCJNE:
			target = positions[n.ordinal]
			v = v.union(live[target])
		}
		if n.op != opRET && (info.slots == nil || n.op != opLCALL && n.op != opCALL) {
			v, drop[j] = beforeMove(n, v, info.safe, m.FrameBase)
		}
		return v, target
	})
	if info.slots != nil {
		info.promote(a.nodes, live, drop, positions, labels, m.FrameBase, across, scratch)
	}
	if (across || info.slots == nil) && peepholeAllowed(a) {
		reuseBorrow(a, live, drop)
		shortenCarryLoads(a, live, drop)
		shortenTests(a, live, drop)
		maskBitChoices(a, live, drop)
		shortenRegisterUpdates(a, live, drop)
	}
	out = a.nodes[:0]
	deadA := drop[:0] // Reuse the drop bitmap as instructions are compacted.
	for j := range a.nodes {
		n := &a.nodes[j]
		// Copy reuse can exploit A == 0 on the taken edge. A table
		// delivers a byte offset instead, so require a dead accumulator.
		if n.op == opJMP {
			n.caseTest = !live[positions[n.ordinal]].has(acc)
		} else if n.caseTest && live[positions[n.ordinal]].has(acc) {
			n.caseTest = false
		}
		if !drop[j] {
			deadA = append(deadA, !live[j+1].has(acc))
			out = retainNode(out, a.nodes, j)
		}
	}
	a.nodes = out
	compactZeros(a, deadA)
	if info.slots != nil && !across {
		// Promotion exposes copies through registers that were frame
		// accesses during the first forwarding pass.
		forwardRegisters(a)
	}
}

func beforeMove(n *node, v, safe byteSet, bases map[string]int) (byteSet, bool) {
	const all = ^uint64(0)

	read := func(src int) {
		v.include(src)
		if src == 0xd0 {
			v.include(acc)
		}
	}
	// Explicit direct references to SFRs (including ACC) are observable.
	// Only the implicit accumulator operand may be treated as scratch.
	move := func(dst, src int, sfr bool) (byteSet, bool) {
		if !sfr && safe.has(dst) && !v.has(dst) && (src < 0 || safe.has(src)) {
			return v, true
		}
		v.exclude(dst)
		if src >= 0 {
			read(src)
		}
		return v, false
	}
	switch n.op {
	case opINLINE:
		// Reads include every declared input, even on a conditional path.
		// Never assume an output is written on every path.
		v = v.union(n.inline().reads)
	case opLCALL, opCALL:
		// Byte arguments use R3..R5. Protect all possible incoming
		// parameter slots and propagate live caller storage across calls.
		v[0] &^= 255
		v[0] |= 0x38
		v.exclude(acc)
		// Mark [floor, 128) in two words. A shift by 64 or
		// more contributes no bits to that word.
		floor := bases[n.label]
		v[0] |= all << floor
		v[1] |= all << max(0, floor-64)
	case opMOVDD, opMOVDR, opMOVRD:
		return move(n.args[0], n.args[1], n.args[0] >= 128 || n.args[1] >= 128)
	case opMOVDA, opMOVRA:
		return move(n.args[0], acc, n.args[0] >= 128)
	case opMOVAD, opMOVAR:
		return move(acc, n.args[0], n.args[0] >= 128)
	case opMOVDI, opMOVRI:
		return move(n.args[0], -1, n.args[0] >= 128)
	case opMOVAI, opCLR_A:
		return move(acc, -1, false)
	case opMOVR0A:
		return move(0, acc, false)
	case opMOVR6A:
		return move(6, acc, false)
	case opXCHR6:
		read(acc)
		read(6)
	case opMOVDAtR0:
		v.exclude(n.args[0])
		read(0)
	case opMOVAAtR0:
		v.exclude(acc)
		read(0)
	case opMOVXAAtDPTR:
		v.exclude(acc)
	case opMOVAtR0A, opMOVXAtR0A, opXCHAtR0:
		read(0)
		read(acc)
	case opMOVAtR0I, opDJNZR0:
		read(0)
	case opMOVAtR1D:
		read(1)
		read(n.args[0])
	case opMOVAtR0D:
		read(0)
		read(n.args[0])
	case opDJNZ, opINC, opDEC, opINCR, opDECR:
		read(n.args[0])
	case opJB, opJNB, opMOVCBIT, opCPLBIT, opCLRBIT, opSETBIT, opMOVBITC:
		if b := n.args[0]; b >= 128 {
			read(b & 0xf8)
		} else {
			read(0x20 + b/8)
		}

	// Logical operations and circular rotations write only A and its
	// parity bit. A PSW read also keeps the accumulator live. Keep
	// explicit reads from globals, volatile storage and SFRs observable.
	case opANL, opORL, opXRL, opANLR, opORLR, opXRLR:
		if !v.has(acc) && n.args[0] < 128 && safe.has(n.args[0]) {
			return v, true
		}
		read(n.args[0])
		read(acc)
	case opANLI, opORLI, opXRLI, opCPL_A, opINCA, opDECA, opRL_A, opRR_A, opSWAP_A:
		if !v.has(acc) {
			return v, true
		}
		read(acc)
	case opADD, opADDC, opSUBB, opADDR, opADDCR, opSUBBR:
		read(n.args[0])
		read(acc)
	case opMULAB, opDIVAB:
		read(acc)
		read(0xf0)
	case opJZ, opJNZ, opCJNE, opRRC, opRLC, opADDI, opADDCI, opSUBBI, opMOVC, opMOVXAtDPTRA:
		read(acc)
	case opANLDI, opORLDI, opXRLDI:
		read(n.args[0])
	case opCPLC, opCLR, opJC, opJNC, opJMP, opLJMP, opSJMP, opNOP, opMOVDPTR, opINCDPTR:
	default:
		v = byteSet{all, all, all, all}
	}
	return v, false
}

// Promotion can put both ends of an accumulator update in the same
// register. If A is live, reload it from the updated register.
func shortenRegisterUpdates(a *Asm, live []byteSet, drop []bool) {
	save, before, prev := -1, -1, -1
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.marker || drop[j] {
			continue
		}
		if n.op == opMOVRA && before >= 0 {
			x, op := a.nodes[before], a.nodes[prev]
			if x.op == opMOVAR && (op.op == opINCA || op.op == opDECA) &&
				(x.args[0] == n.args[0] || shortenPostfixCopy(a, live, drop, save, before, j)) {
				a.nodes[j].op = opINCR
				if op.op == opDECA {
					a.nodes[j].op = opDECR
				}
				if a.multi {
					a.nodes[j].mergeSources(x)
					a.nodes[j].mergeSources(op)
				}
				drop[before] = true
				if live[j+1].has(acc) {
					a.nodes[prev] = a.nodes[j]
					a.nodes[j] = x
				} else {
					drop[prev] = true
				}
			}
		}
		save, before, prev = before, prev, j
	}
}

// A postfix update saves the old register before loading A. Update
// the original in place if the accumulator is dead. Forward the saved
// value directly to its final register when the temporary dies at the copy.
func shortenPostfixCopy(a *Asm, live []byteSet, drop []bool, save, load, update int) bool {
	if save < 0 || live[update+1].has(acc) {
		return false
	}
	old := &a.nodes[save]
	if old.op != opMOVRD || old.args[0] != a.nodes[load].args[0] || old.args[1] != a.nodes[update].args[0] {
		return false
	}
	for j := update + 1; j < len(a.nodes); j++ {
		n := a.nodes[j]
		if n.marker || drop[j] {
			continue
		}
		if n.op == opMOVDR && n.args[0] < 8 && n.args[0] != old.args[1] && n.args[1] == old.args[0] && !live[j+1].has(old.args[0]) {
			old.args = []int{n.args[0], old.args[1]}
			if a.multi {
				old.mergeSources(n)
			}
			drop[j] = true
			return true
		}
		break
	}
	return false
}
