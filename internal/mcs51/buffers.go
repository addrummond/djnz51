package mcs51

import (
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// A collection can evict scratch arrays from sync.Pool between trials.
// Keep an explicitly bounded free list with the shared worker budget. This
// also lets a worker reuse storage released on another processor. Separate
// builds never retain one another's input through this pool.
type assemblyBuffers struct {
	mu        sync.Mutex
	available int
	peakNodes atomic.Int64
	nodes     [len(nodeBuffers)][]spareBuffer[[]node]
	pages     [len(pageBuffers)][]spareBuffer[*pageBuffer]
	orders    []spareBuffer[*orderBuffer]
	moves     []spareBuffer[*moveScratch]
	schedules []spareBuffer[*scheduleScratch]
}

// Estimate space on a 64-bit host, including alignment. Page orders also
// own address, symbol and label storage. The allowance covers idle buffers
// only. An active trial's memory is accounted for in workerCount.
const nodeBytes = 112
const pageStepBytes = 20

func newAssemblyBuffers() *assemblyBuffers {
	return &assemblyBuffers{available: int(min(256<<20, debug.SetMemoryLimit(-1)/8))}
}

func (m *searchMemo) assemblyPool() *assemblyBuffers {
	if m == nil {
		return nil
	}
	if m.buffers != nil {
		return m.buffers
	}
	return m.parent.assemblyPool()
}

type spareBuffer[T any] struct {
	data  T
	bytes int
}

func reuseBuffer[T any](p *assemblyBuffers, free *[]spareBuffer[T]) T {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := len(*free) - 1
	if i < 0 {
		var zero T
		return zero
	}
	x := (*free)[i]
	clear((*free)[i:])
	*free = (*free)[:i]
	p.available += x.bytes
	return x.data
}

func retainBuffer[T any](p *assemblyBuffers, free *[]spareBuffer[T], data T, bytes int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if bytes <= p.available {
		p.available -= bytes
		*free = append(*free, spareBuffer[T]{data, bytes})
	}
}

func (p *assemblyBuffers) borrowMoves() *moveScratch {
	if p == nil {
		return moveBuffers.Get().(*moveScratch)
	}
	if b := reuseBuffer(p, &p.moves); b != nil {
		return b
	}
	return new(moveScratch)
}

func (p *assemblyBuffers) recycleMoves(b *moveScratch) {
	if p == nil {
		b.release()
		return
	}
	clear(b.graph)
	bytes := 32*cap(b.live) + 16*(cap(b.seen)+cap(b.graph)) + 8*cap(b.region) + cap(b.busy) + cap(b.drop)
	retainBuffer(p, &p.moves, b, bytes)
}

// A source marker plus two instructions per IR operation can put a
// program outside the reusable size classes even when it fits easily.
// Use the largest complete emission seen in this build to refine the
// estimate. Clamp it for variants with very different instruction counts.
// This affects initial capacity only. Emission can always grow the slice.
func (p *assemblyBuffers) initialNodes(count int) []node {
	need := 3 * count
	if p != nil {
		if n := int(p.peakNodes.Load()); n > 0 && n <= maxPooledNodes {
			need = min(need, max(2*count, n))
		}
	}
	return p.nodesFor(need)
}

func (p *assemblyBuffers) observeNodes(n int) {
	if p == nil {
		return
	}
	for old := p.peakNodes.Load(); old < int64(n); old = p.peakNodes.Load() {
		if p.peakNodes.CompareAndSwap(old, int64(n)) {
			return
		}
	}
}
