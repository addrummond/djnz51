package ir

import (
	"reflect"
	"slices"
	"testing"
)

func TestRepairRegeneratesInputs(t *testing.T) {
	f := Func{Name: "add", Params: []Type{Uint}, Ret: Uint, Temps: []Type{Uint, Uint, Uint, Uint}, Code: []Inst{
		{Op: OpParam, Dst: 0},
		{Op: OpConst, Dst: 1, Value: 9},
		{Op: OpJmp, Target: 3},
		{Op: OpAdd, Dst: 2, X: 0, Y: 1},
		{Op: OpAdd, Dst: 3, X: 2, Y: 0},
		{Op: OpRet, X: 3},
	}}
	mapping := f.RepairLifetimes()
	if len(f.Locals) != 0 || len(f.Code) != 6 || f.Code[0].Op != OpJmp || f.Code[0].Target != mapping[3] || f.Code[1].Op != OpConst || f.Code[2].Op != OpParam || f.Code[3].X != f.Code[4].Y {
		t.Fatalf("expected one regenerated parameter and constant: %+v", f)
	}
	p := mustParseIR(t, "unsigned int add(unsigned int v){return v+9+v;} void main(){add(3);}")
	p.Funcs[0] = f
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if v, err := newMachine(p).run("add", 123); err != nil || v != 255 {
		t.Fatal(v, err)
	}
}

func TestRepairVolatileAndSlotReuse(t *testing.T) {
	// Both values are needed after the first branch. Only the second
	// remains live when the third value needs storage.
	p := mustParseIR(t, `
	volatile unsigned char input, output;
	void send(unsigned char a,unsigned char b){output=a;output=b;}
	void main(){send(input,input);}`)
	f := &p.Funcs[1]
	f.Locals = []Global{{Name: "@spill.main.0", Type: Byte}}
	f.Temps = []Type{Byte, Byte, Byte}
	f.Code = []Inst{
		{Op: OpLoad, Name: "input", Dst: 0, Line: 4, Origin: "a.c"},
		{Op: OpLoad, Name: "input", Dst: 1},
		{Op: OpJmp, Target: 3},
		{Op: OpStore, Name: "output", X: 0, Line: 7, Origin: "b.c"},
		{Op: OpLoad, Name: "input", Dst: 2},
		{Op: OpJmp, Target: 6},
		{Op: OpCall, Name: "send", Args: []int{1, 2}, Dst: -1},
		{Op: OpRet, X: -1},
	}
	original := *f
	if p.Verify() == nil {
		t.Fatal("expected cross-block operands")
	}
	mapping := f.RepairLifetimes()
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if len(f.Locals) != 3 || f.Code[1].Name != f.Code[mapping[4]+1].Name || f.Code[1].Name == "@spill.main.0" {
		t.Fatalf("incorrect spill allocation: %+v", f)
	}
	if f.Code[1].Origin != "a.c" || f.Code[mapping[3]].Origin != "b.c" {
		t.Fatal("lost source origin")
	}
	if !slices.Equal(original.Code[6].Args, []int{1, 2}) {
		t.Fatal("modified shared operands")
	}
	again := original
	again.RepairLifetimes()
	if !reflect.DeepEqual(*f, again) || f.RepairLifetimes() != nil {
		t.Fatal("repair not stable")
	}
	m := newMachine(p)
	var sample uint64
	m.read = func(string) (uint64, error) { sample++; return sample, nil }
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"input", false, 1}, {"input", false, 2}, {"output", true, 1}, {"input", false, 3}, {"output", true, 2}, {"output", true, 3}}
	if !slices.Equal(m.trace, want) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}

func TestRepairLoopLifetime(t *testing.T) {
	// The first input is read once before the loop. Each iteration
	// also needs a short-lived slot for a fresh input.
	p := mustParseIR(t, "volatile unsigned char input,output; void main(){output=input;}")
	f := &p.Funcs[0]
	f.Temps = []Type{Byte, Byte}
	f.Code = []Inst{
		{Op: OpLoad, Name: "input", Dst: 0},
		{Op: OpStore, Name: "output", X: 0},
		{Op: OpLoad, Name: "input", Dst: 1},
		{Op: OpJmp, Target: 4},
		{Op: OpJz, X: 1, Target: 1},
		{Op: OpRet, X: -1},
	}
	f.RepairLifetimes()
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	samples := []uint64{42, 0, 1}
	m.read = func(string) (uint64, error) { v := samples[0]; samples = samples[1:]; return v, nil }
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"input", false, 42}, {"output", true, 42}, {"input", false, 0}, {"output", true, 42}, {"input", false, 1}}
	if !slices.Equal(m.trace, want) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}
