package mcs51

import "sync"

var labelScratch = sync.Pool{New: func() any { return new(registerLabels) }}

// Register passes remove transfers or copy existing targets. Bind the
// initial references once, then rebuild only the facts invalidated by
// compaction and branch rewrites. ID zero denotes an unreferenced label.
type registerLabels struct {
	calls        [][]int
	states       []valueState
	live         []byte // Scratch between whole-program forwarding and ABI trials.
	positions    []int
	next         []int
	entry        []bool
	targets      []bool
	peepholeSafe bool
	rawCJNE      bool // Raw displacements have no symbolic destination.
}

func bindRegisterLabels(nodes []node) *registerLabels {
	ids := borrowLabels()
	defer releaseLabels(ids)
	var rawCJNE bool
	for i := range nodes {
		n := &nodes[i]
		n.ordinal = 0
		if n.op == opCJNE && n.label == "" {
			rawCJNE = true
		}
		if n.kind == instructionNode && n.label != "" {
			id := ids[n.label]
			if id == 0 {
				id = len(ids) + 1
				ids[n.label] = id
			}
			n.ordinal = uint32(id)
		}
	}
	for i := range nodes {
		n := &nodes[i]
		if n.kind == labelNode {
			n.ordinal = uint32(ids[n.label])
			if n.ordinal != 0 {
				n.marker = false
			}
		}
	}
	r := labelScratch.Get().(*registerLabels)
	r.rawCJNE = rawCJNE
	r.peepholeSafe = false
	clear(resizeScratch(&r.positions, len(ids)+1))
	clear(resizeScratch(&r.targets, len(ids)+1))
	return r
}

func (r *registerLabels) release() {
	if cap(r.states) <= 1024 && cap(r.next) <= maxPooledNodes && cap(r.positions) <= maxPooledNodes {
		labelScratch.Put(r)
	}
}

func (a *Asm) registerIndex() *registerLabels {
	if a.refs != nil {
		return a.refs
	}
	return bindRegisterLabels(a.nodes)
}

func (a *Asm) registerTargets() []bool {
	return a.registerIndex().refresh(a.nodes)
}

// refresh records the current label nodes. simplifyBranches uses the same
// scratch space for the next executable instruction at each label.
func (r *registerLabels) refresh(nodes []node) []bool {
	targets := r.targets
	clear(targets)
	for i := range nodes {
		n := &nodes[i]
		if n.kind == labelNode && n.ordinal != 0 {
			r.positions[n.ordinal] = i
		}
		if n.kind == instructionNode && n.label != "" {
			targets[n.ordinal] = true
		}
	}
	return targets
}
