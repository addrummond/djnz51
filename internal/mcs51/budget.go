package mcs51

import (
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// Use host capacity rather than fluctuating free pages. Recheck the Go
// memory limit on each search because the caller can change it at runtime.
var systemMemory = sync.OnceValue(physicalMemory)

func searchParallelism(instructions int) int {
	budget := searchBudget(systemMemory(), debug.SetMemoryLimit(-1))
	return workerCount(instructions, runtime.GOMAXPROCS(0), budget)
}

func searchBudget(ram uint64, limit int64) int64 {
	if ram == 0 {
		return min(limit, 8<<30)
	}
	// Divide first so the product cannot overflow.
	return int64(min((ram/4)*3, uint64(limit)))
}

// Worker storage includes simultaneous assembly streams, page buffers,
// outline indices and an IR copy. Leave half the working budget available
// for shared inputs, memoized analyses and the garbage collector.
func workerCount(instructions, cpus int, budget int64) int {
	available := budget / 2
	// Charge the fixed scratch separately from the compact assembly
	// and IR arrays. Keep extra collector headroom under tight limits.
	perWorker := int64(16<<20) + int64(instructions)*(3<<10)
	if budget < 1536<<20 {
		perWorker = max(perWorker, 8<<20+int64(instructions)*(10<<10))
	}
	return max(1, int(min(int64(cpus), available/perWorker)))
}

// The calling goroutine already owns one worker. Nested searches can
// borrow idle workers, but must always make progress with the caller alone.
// Final placement has its own memo and shares the enclosing build's slots.
func (m *searchMemo) workerSlots() chan struct{} {
	var slots chan struct{}
	if m != nil {
		slots = m.slots
		if slots == nil && m.parent != nil {
			slots = m.parent.slots
		}
	}
	return slots
}

func (m *searchMemo) fork(wg *sync.WaitGroup, work func()) bool {
	slots := m.workerSlots()
	select {
	case slots <- struct{}{}:
		wg.Go(func() {
			defer func() { <-slots }()
			work()
		})
		return true
	default:
		return false
	}
}

func (m *searchMemo) pair(first, second func()) {
	var wg sync.WaitGroup
	if !m.fork(&wg, first) {
		first()
	}
	second()
	wg.Wait()
}

func (m *searchMemo) parallel(n, limit int, task func(int)) {
	if limit <= 1 || n <= 1 {
		for i := range n {
			task(i)
		}
		return
	}
	var wg sync.WaitGroup
	var next atomic.Int64
	run := func() {
		for {
			i := int(next.Add(1)) - 1
			if i >= n {
				return
			}
			task(i)
		}
	}
	// The outer search may be using every slot when this round starts.
	// Let workers finishing other rounds join while tasks remain. Never
	// wait for a slot on the caller, which might itself own the last one.
	slots := m.workerSlots()
	workers := min(limit, n, cap(slots)+1)
	for i := 1; i < workers; i++ {
		if m.fork(&wg, run) {
			continue
		}
		done := make(chan struct{})
		wg.Go(func() {
			for j := i; j < workers && next.Load() < int64(n); j++ {
				select {
				case slots <- struct{}{}:
					wg.Go(func() { defer func() { <-slots }(); run() })
				case <-done:
					return
				}
			}
		})
		run()
		close(done)
		wg.Wait()
		return
	}
	run()
	wg.Wait()
}

// Admission is approximate for pointer-rich plans. Eviction changes only
// the work performed. A reader retains its immutable value across Clear.
type memoBudget struct {
	used atomic.Int64
	mu   sync.Mutex
}

func (b *memoBudget) admit(entries *sync.Map, cost, limit int64) bool {
	if cost > limit {
		return false
	}
	if b.used.Add(cost) <= limit {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used.Load() > limit {
		entries.Clear()
		b.used.Store(cost)
	}
	return true
}
