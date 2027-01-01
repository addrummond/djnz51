package mcs51

import "testing"

func TestAssemblyBufferBudget(t *testing.T) {
	// Exactly one minimum-size node buffer fits. All child searches draw
	// from the parent's allowance, but a second build has its own buffers.
	const allowance = 512 * nodeBytes
	p := &assemblyBuffers{available: allowance}
	build := &searchMemo{buffers: p}
	child := &searchMemo{parent: build}
	a := Asm{owner: p, nodes: p.nodesFor(10), spare: child.assemblyPool().nodesFor(10)}
	a.Label("first")
	a.spare = append(a.spare, node{label: "spare"})
	a.releaseNodes()
	if p.available != 0 || len(p.nodes[0]) != 1 || a.nodes != nil || a.spare != nil {
		t.Fatal("unexpected retained node storage")
	}
	b := child.assemblyPool().nodesFor(512)
	if p.available != allowance || len(b) != 0 || b[:1][0].label != "" {
		t.Fatal("node storage was not cleared and debited on reuse")
	}
	b = append(b, node{label: "owned"})
	c := p.nodesFor(1)
	c = append(c, node{label: "concurrent"})
	if b[0].label != "owned" {
		t.Fatal("concurrent owners of one buffer")
	}
}

func TestReuseAssemblyScratch(t *testing.T) {
	p := newAssemblyBuffers()
	// Use a fixed allowance even under a small runtime memory limit.
	p.available = 1 << 20
	first := p.pagesFor(301)
	first.asm.Label("previous")
	first.labels["previous"] = 7
	first.positions = append(first.positions, 1)
	first.release()
	next := p.pagesFor(510)
	if next != first || len(next.asm.nodes) != 0 || len(next.pcs) != 510 || len(next.labels) != 0 || len(next.positions) != 0 {
		t.Fatal("stale placement state")
	}
	scratch := p.borrowMoves()
	scratch.graph = []moveEdges{{first: 1, next: 9, entry: true}}
	p.recycleMoves(scratch)
	other := p.borrowMoves()
	if other != scratch || other.graph[0] != (moveEdges{}) || p.available != 1<<20 {
		t.Fatal("stale move graph or unbalanced buffer accounting")
	}
	order := p.borrowOrder(800)
	order.release()
	if p.available >= 1<<20 || p.borrowOrder(86) != order || len(order.steps) != 86 || p.available != 1<<20 {
		t.Fatal("page order did not reuse its budgeted storage")
	}
}

func TestEmissionCapacity(t *testing.T) {
	p := newAssemblyBuffers()
	if n := cap(p.initialNodes(400)); n != 2048 {
		t.Fatal("first emission", n)
	}
	p.observeNodes(800)
	if n := cap(p.initialNodes(400)); n != 1024 {
		t.Fatal("expected smaller size class", n)
	}
	p.observeNodes(1200)
	p.observeNodes(800)
	if n := cap(p.initialNodes(400)); n != 2048 {
		t.Fatal("lost larger emission", n)
	}
	if n := cap(p.initialNodes(1)); n != 512 {
		t.Fatal("small trial", n)
	}
	const count = maxPooledNodes / 2
	p.observeNodes(maxPooledNodes)
	if n := cap(p.initialNodes(count)); n != maxPooledNodes {
		t.Fatal("last reusable class", n)
	}
	p.observeNodes(maxPooledNodes + 1)
	if n := cap(p.initialNodes(count)); n != 3*count {
		t.Fatal("unpooled trial", n)
	}
}
