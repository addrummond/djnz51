package mcs51

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestSearchBudget(t *testing.T) {
	if workerCount(100, 16, 2<<30) != 16 || workerCount(100000, 16, 2<<30) != 1 || workerCount(1000, 4, 1) != 1 || workerCount(100, 2, 2<<30) != 2 {
		t.Fatal("invalid parallelism")
	}
	var b memoBudget
	var m sync.Map
	if !b.admit(&m, 10, 16) {
		t.Fatal("first entry rejected")
	}
	m.Store(1, true)
	if !b.admit(&m, 10, 16) || b.admit(&m, 17, 16) {
		t.Fatal("bad admission")
	}
	if _, ok := m.Load(1); ok {
		t.Fatal("retained evicted generation")
	}
}

func TestWorkerBudgetHeadroom(t *testing.T) {
	// Preserve room for the collector on systems with a small soft heap.
	if tight, normal := workerCount(16000, 12, 512<<20), workerCount(16000, 12, 2<<30); tight != 1 || normal != 8 {
		t.Fatalf("tight=%d normal=%d", tight, normal)
	}
}

func TestSharedSearchWorkers(t *testing.T) {
	for _, n := range []int{1, 4} {
		m := &searchMemo{slots: make(chan struct{}, n-1)}
		child := &searchMemo{parent: m}
		// Hold every worker at the outer level. A nested search must finish
		// on the caller without waiting for its own parent to release a slot.
		var ready sync.WaitGroup
		ready.Add(n)
		var seen [4][7]int
		m.parallel(n, n, func(i int) {
			ready.Done()
			ready.Wait()
			child.parallel(7, 7, func(j int) { seen[i][j]++ })
		})
		if len(m.slots) != 0 {
			t.Fatal("leaked worker")
		}
		for i := range n {
			for j, v := range seen[i] {
				if v != 1 {
					t.Fatalf("task %d,%d ran %d times", i, j, v)
				}
			}
		}
	}
}

func TestParallelSearchOutput(t *testing.T) {
	// Both parameters offer constant-argument splits on the same graph.
	src := []byte(`
 volatile unsigned char input;
 volatile unsigned long out;
 unsigned long scale(unsigned long x,unsigned char n,unsigned char d){
 return (x*n+7)/d;
 }
 void main(void){
 for(;;){
 out=scale(input,3,4);
 out=scale(input,5,8);
 out=scale(input,5,4);
 }
 }`)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	serial, err := Compile(src, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{2, 4, 8} {
		runtime.GOMAXPROCS(n)
		parallel, err := Compile(src, false)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, parallel, serial)
	}
}

func TestParallelSearchJoinsLate(t *testing.T) {
	m := &searchMemo{slots: make(chan struct{}, 1)}
	m.slots <- struct{}{}
	joined := make(chan struct{})
	m.parallel(2, 2, func(i int) {
		if i == 0 {
			// A different search releases the worker after this one has started.
			<-m.slots
			select {
			case <-joined:
			case <-time.After(5 * time.Second):
				t.Error("idle worker did not join the active search")
			}
		} else {
			close(joined)
		}
	})
	if len(m.slots) != 0 {
		t.Fatal("leaked worker")
	}
}
