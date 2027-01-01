package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"maps"
	"slices"
	"sync"
)

type conventionPlan struct {
	before, after, replace map[int]node
	saving                 int
}

// Keep two independent plans while comparing argument lanes. The
// winning edits are copied into the combined plan before either is reused.
var conventionBuffers = sync.Pool{New: func() any {
	plans := new([3]conventionPlan)
	for i := range plans {
		plans[i] = conventionPlan{map[int]node{}, map[int]node{}, map[int]node{}, 0}
	}
	return plans
}}

func (b *conventionPlan) reset() {
	clear(b.before)
	clear(b.after)
	clear(b.replace)
	b.saving = 0
}

// Redirect a final assignment into A. An empty replacement means A
// already holds the value. Keep the original read, including SFR reads.
func accumulatorSource(n node, addr int) (node, bool) {
	if n.op == opMOVR6A && addr == 6 {
		return node{}, true
	}
	if len(n.args) == 0 || n.args[0] != addr {
		return node{}, false
	}
	switch n.op {
	case opMOVRA, opMOVDA:
		return node{}, true
	case opMOVRI, opMOVDI:
		n.op, n.args = opMOVAI, n.args[1:]
		if n.args[0] == 0 {
			n.op, n.args = opCLR_A, nil
		}
	case opMOVRD, opMOVDR, opMOVDD:
		n.op, n.args = opMOVAD, n.args[1:]
		shortenRegister(&n)
	default:
		return node{}, false
	}
	return n, true
}

func (b *conventionPlan) rewrite(i int, old, n node) {
	b.saving += instrSize(old)
	if n.op != opNone {
		b.saving -= instrSize(n)
	}
	b.replace[i] = n
}

// At C call boundaries A is scratch. For each function try sending one
// argument byte in A and independently returning one result byte in A.
// Run after register allocation and before introducing machine helpers.
// Every caller and every return must agree, including slow paths where
// the ordinary register still needs an explicit copy.
func (a *Asm) accumulatorCalls(p *ir.Program, slots map[string]frame, borrowed borrowedParams) *Asm {
	return a.planAccumulatorCalls(p, slots, borrowed, nil)
}

func (a *Asm) planAccumulatorCalls(p *ir.Program, slots map[string]frame, borrowed borrowedParams, choices map[string]accumulatorABI) *Asm {
	labels := borrowLabels()
	defer releaseLabels(labels)
	refs := a.registerIndex()
	clear(refs.targets)
	// Collect call sites by the same symbol ID used for branch targets.
	calls := resizeScratch(&refs.calls, len(refs.positions))
	for i := range calls {
		calls[i] = calls[i][:0]
	}
	for j, n := range a.nodes {
		if n.marker {
			continue
		}
		if n.kind == labelNode {
			labels[n.label] = j
			if n.ordinal != 0 {
				refs.positions[n.ordinal] = j
			}
			continue
		}
		if n.op == opCJNE && n.label == "" {
			return nil
		}
		if n.label != "" {
			refs.targets[n.ordinal] = true
		}
		if n.op == opLCALL {
			calls[n.ordinal] = append(calls[n.ordinal], j)
		}
	}
	// For inline assembly, use the exact result mask alongside the
	// declared inputs. Keeping R5 live through a byte wrapper would
	// prevent passing its accumulator operand directly in A.
	results := map[int]byte{}
	for _, f := range p.Funcs {
		if !slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Assembly() != nil }) {
			continue
		}
		for j := labels[f.Name]; j < labels["@end."+f.Name]; j++ {
			if a.nodes[j].op == opRET {
				results[j] = ((1 << width(f.Ret)) - 1) << resultReg(f.Ret)
			}
		}
	}
	live := registerLiveness(a, refs.positions, results)
	plans := conventionBuffers.Get().(*[3]conventionPlan)
	defer func() {
		if len(a.nodes) > maxPooledNodes {
			return
		}
		for i := range plans {
			plans[i].reset()
		}
		conventionBuffers.Put(plans)
	}()
	trial, best := &plans[0], &plans[1]
	before, after, replace := plans[2].before, plans[2].after, plans[2].replace
	// A move between two calls may belong to either convention. Never
	// fold it twice or move a transfer across another entry point.
	neighbor := func(i, step int) int {
		j := i + step
		for j >= 0 && j < len(a.nodes) && a.nodes[j].kind == labelNode && !refs.targets[a.nodes[j].ordinal] {
			j += step
		}
		if j < 0 || j >= len(a.nodes) || a.nodes[j].kind != instructionNode {
			return -1
		}
		if _, used := replace[j]; used {
			return -1
		}
		return j
	}
	plan := func(r int, send, receive []int) bool {
		b := trial
		b.reset()
		for _, i := range send {
			j := neighbor(i, -1)
			if j >= 0 {
				if n, ok := accumulatorSource(a.nodes[j], r); ok {
					b.rewrite(j, a.nodes[j], n)
					continue
				}
			}
			// Only defer a frame store to the callee when every call
			// ends with that store. Never add a read of the frame.
			if r >= 8 {
				return false
			}
			b.before[i] = node{op: opMOVAR, args: byteOperand(r), line: a.nodes[i].line, origin: a.nodes[i].origin}
			b.saving--
		}
		for _, i := range receive {
			j := neighbor(i, 1)
			if r >= 8 {
				// Keep the slot available for later reads. A still holds
				// the incoming byte if the first instruction reloads it.
				if j >= 0 && a.nodes[j].op == opMOVAD && a.nodes[j].args[0] == r {
					b.rewrite(j, a.nodes[j], node{})
				}
				b.after[i] = node{op: opMOVDA, args: byteOperand(r)}
				b.saving -= 2
				continue
			}
			if _, taken := b.replace[j]; j >= 0 && !taken {
				n := a.nodes[j]
				move := node{op: opMOVRA, args: byteOperand(r), line: n.line, origin: n.origin}
				if foldRegisterMove(&move, &n, live[j+1]) {
					b.rewrite(j, n, move)
					continue
				}
			}
			b.after[i] = node{op: opMOVRA, args: byteOperand(r), line: a.nodes[i].line, origin: a.nodes[i].origin}
			b.saving--
		}
		if b.saving <= best.saving {
			return false
		}
		best, trial = trial, best
		return true
	}
	apply := func(b *conventionPlan) {
		if b.saving > 0 {
			maps.Copy(before, b.before)
			maps.Copy(after, b.after)
			maps.Copy(replace, b.replace)
			b.reset()
		}
	}
	var exits []int
	for _, f := range p.Funcs {
		start, ok := labels[f.Name]
		if !ok {
			continue
		}
		sites := calls[a.nodes[start].ordinal]
		if len(sites) == 0 || f.Name == "main" {
			continue
		}
		var choice accumulatorABI
		for j, t := range f.Params {
			if borrowed[f.Name][j] {
				continue
			}
			r := argReg(j)
			if j >= registerArgs || !t.IsByte() {
				r = slots[f.Name].params[j]
				if r < 8 || r+width(t) > 128 {
					continue
				}
			}
			for k := range width(t) {
				addr := r + k
				if reg, ok := slots[f.Name].incoming[addr]; ok {
					addr = reg
				}
				if plan(addr, sites, []int{start}) {
					choice.input, choice.lane = j+1, k
				}
			}
		}
		apply(best)
		if width(f.Ret) > 0 {
			exits = exits[:0]
			for j := start; j < labels["@end."+f.Name]; j++ {
				if a.nodes[j].op == opRET {
					exits = append(exits, j)
				}
			}
			if len(exits) > 0 {
				for k := range width(f.Ret) {
					if plan(resultReg(f.Ret)+k, exits, sites) {
						choice.output = k + 1
					}
				}
				apply(best)
			}
		}
		if choices != nil {
			choices[f.Name] = choice
		}
	}
	if len(replace) == 0 {
		return nil
	}
	out := a.owner.nodesFor(len(a.nodes))
	for j, n := range a.nodes {
		if x, ok := before[j]; ok {
			out = append(out, x)
		}
		if x, ok := replace[j]; !ok {
			out = append(out, n)
		} else if x.op != opNone {
			out = append(out, x)
		}
		if x, ok := after[j]; ok {
			out = append(out, x)
		}
	}
	return &Asm{owner: a.owner, nodes: out}
}
