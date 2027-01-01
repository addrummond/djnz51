package ir

import "testing"

func TestSlotFoldRequiresThreadOwner(t *testing.T) {
	p := Program{Listing: true, Interrupts: map[int]string{1: "handler"}, Funcs: []Func{
		{Name: "main", Code: []Inst{{Op: OpCall, Name: "thrd_current", Line: 1}}},
		{Name: "handler", Ret: Void, Code: []Inst{{Op: OpCall, Name: "thrd_current.irq1", Line: 2}}},
		{Name: "thrd_current", File: "<scheduler>"},
		{Name: "thrd_current.irq1", File: "<scheduler>"},
	}}
	if _, _, err := p.specializeSlots(); err != nil {
		t.Fatal(err)
	}
	if p.Funcs[0].Code[0].Op != OpConst || p.Funcs[1].Code[0].Op != OpCall || len(p.SlotFolds) != 1 || p.SlotFolds[0].Ref != 1 {
		t.Fatal(p.Funcs, p.SlotFolds)
	}
}
