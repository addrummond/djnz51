package mcs51

import (
	"math/rand"
	"slices"
	"testing"
)

// Dense iteration is independent of the sparse solver's edge selection.
func TestSparseLiveness(t *testing.T) {
	rng := rand.New(rand.NewSource(8051))
	for trial := range 500 {
		n := 10 + rng.Intn(150)
		type op struct {
			target     int
			read, kill byte
		}
		code := make([]op, n)
		for i := range code {
			op := &code[i]
			op.target = -1
			switch rng.Intn(5) {
			case 0, 1:
				op.target = rng.Intn(n)
			case 2:
				op.kill = 255
			default:
				op.kill = 1 << rng.Intn(8)
				op.read = 1 << rng.Intn(8)
			}
		}
		before := func(live []byte, i int) byte {
			op := code[i]
			v := live[i+1]&^op.kill | op.read
			if op.target >= 0 {
				v |= live[op.target]
			}
			return v
		}
		want := make([]byte, n+1)
		for changed := true; changed; {
			changed = false
			for i := n - 1; i >= 0; i-- {
				if v := before(want, i); v != want[i] {
					changed = true
					want[i] = v
				}
			}
		}
		got := make([]byte, n+1)
		solveLive(got, func(e branchEdge) bool { return got[e.to]&^got[e.from] != 0 }, func(i int) (byte, int) { return before(got, i), code[i].target })
		if !slices.Equal(got, want) {
			t.Fatalf("trial %d: got %v, want %v", trial, got, want)
		}
	}
}

// Walk each path until carry is read, overwritten or leaves the fragment.
// This exercises back edges and unconditional jumps with no fallthrough.
func TestSparseCarryLiveness(t *testing.T) {
	rng := rand.New(rand.NewSource(8051))
	ops := []opcode{opJNZ, opJMP, opNOP, opCLR, opRLC}
	for trial := range 200 {
		nodes := make([]node, 50)
		for i := range nodes {
			nodes[i] = node{op: ops[rng.Intn(len(ops))], ordinal: uint32(rng.Intn(len(nodes) + 1))}
		}
		got := carryLive(nodes, func(n *node) (int, bool) {
			return int(n.ordinal), int(n.ordinal) < len(nodes)
		})
		for start := range nodes {
			seen := make([]bool, len(nodes))
			var reachesRead func(int) bool
			reachesRead = func(i int) bool {
				if i == len(nodes) {
					return true
				}
				if seen[i] {
					return false
				}
				seen[i] = true
				n := nodes[i]
				switch n.op {
				case opJMP:
					return reachesRead(int(n.ordinal))
				case opJNZ:
					return reachesRead(int(n.ordinal)) || reachesRead(i+1)
				case opRLC:
					return true
				case opCLR:
					return false
				default:
					return reachesRead(i + 1)
				}
			}
			if got[start] != reachesRead(start) {
				t.Fatalf("trial %d, instruction %d: live = %t", trial, start, got[start])
			}
		}
	}
}
