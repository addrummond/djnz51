package ir

import (
	"fmt"
	"testing"

	"github.com/addrummond/djnz51/internal/testcases"
)

func TestInterpreterPrograms(t *testing.T) {
	programs := append([]testcases.Program{testcases.RunningTotal(), testcases.OffsetSample()}, testcases.ByteComparisons()...)
	for _, program := range programs {
		t.Run(program.Name, func(t *testing.T) { checkProgramTrace(t, program) })
	}
}

func checkProgramTrace(t *testing.T, program testcases.Program) {
	t.Helper()
	m := newMachine(mustParseIR(t, program.Source))
	m.budget = 100000
	var want []access
	for i, transaction := range program.Transactions {
		want = append(want, access{"command", false, uint64(transaction.Command)})
		for range transaction.Reads {
			want = append(want, access{"sample", false, uint64(transaction.Sample)})
		}
		if transaction.Response == 1 {
			for j := range program.PaddingWrites {
				want = append(want, access{"padding", true, uint64(j)})
			}
		}
		if i < len(program.Transactions)-1 {
			want = append(want, access{"response", true, uint64(transaction.Response)})
		}
	}
	m.read = func(name string) (uint64, error) {
		index := len(m.trace)
		if index >= len(want) || want[index].write || want[index].name != name {
			return 0, fmt.Errorf("unexpected read of %s at operation %d", name, index)
		}
		return want[index].value, nil
	}
	if _, err := m.run("main"); err != timeout {
		t.Fatalf("expected to stop in finish loop, got %v", err)
	}
	for i := range min(len(m.trace), len(want)) {
		if m.trace[i] != want[i] {
			t.Fatalf("operation %d = %+v, want %+v", i, m.trace[i], want[i])
		}
	}
	if len(m.trace) != len(want) {
		t.Fatalf("interpreter completed %d operations, want %d", len(m.trace), len(want))
	}
}
