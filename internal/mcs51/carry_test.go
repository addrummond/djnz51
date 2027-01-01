package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
)

func TestCarryAcrossBranches(t *testing.T) {
	for _, op := range []string{"CLR", "MOVBITC", "CPLC", "RRC", "ADDCI", "SUBBI", "unknown"} {
		var a Asm
		a.Emit("ADDI", 1)
		a.Label("loop")
		a.Jump("JZ", "use")
		a.Jump("DJNZR0", "loop")
		a.Emit("RET")
		a.Label("use")
		a.Emit(op, 0)
		a.Emit("RET")
		peephole(&a)
		if (a.nodes[0].op == opINCA) != (op == "CLR") {
			t.Errorf("add before %s became %s", op, a.nodes[0].op)
		}
	}
}

func TestComparePreservesLiveValues(t *testing.T) {
	for _, tc := range []struct {
		use  string
		want string
	}{
		{"CLR A", "CJNER"}, {"MOVDA", "JNZ"}, {"ADDCI", "JNZ"}, {"RRC", "JNZ"},
	} {
		var a Asm
		a.Emit("MOVAR", 5)
		a.Emit("XRLI", 42)
		a.Jump("JNZ", "dest")
		a.Emit("RET")
		a.Label("dest")
		a.Emit(tc.use, 0x90)
		a.Emit("RET")
		reduceMoves(&a, &ir.Program{}, Map{})
		found := false
		for _, n := range a.nodes {
			found = found || n.op.String() == tc.want
		}
		if !found {
			t.Errorf("%s: want %s in %v", tc.use, tc.want, a.nodes)
		}
	}
}

func TestBitChoice(t *testing.T) {
	for _, branch := range []string{"JC", "JNC"} {
		for _, k := range []int{1, 2, 8, 16, 28, 64, 128, 255} {
			for _, first := range []int{0, k} {
				var a Asm
				a.Emit("MOVCBIT", 2)
				a.nodes[0].bitTest = true
				a.Jump(branch, "taken")
				a.Emit("MOVRI", 4, first)
				a.Jump("JMP", "done")
				a.Label("taken")
				a.Emit("MOVRI", 4, k-first)
				a.Label("done")
				a.Emit("RET")
				drop := make([]bool, len(a.nodes))
				a.refs = bindRegisterLabels(a.nodes)
				a.refs.refresh(a.nodes)
				maskBitChoices(&a, make([]byteSet, len(a.nodes)+1), drop)
				var b Asm
				for i, n := range a.nodes {
					if !drop[i] {
						b.nodes = append(b.nodes, n)
					}
				}
				peephole(&b)
				img, labels, _, err := b.Build()
				wantSize := map[int]int{1: 6, 2: 7, 8: 7, 16: 7, 28: 8, 64: 7, 128: 6, 255: 6}[k]
				if (branch == "JC") == (first == k) {
					wantSize++
				}
				if err != nil || len(img) != wantSize {
					t.Fatal(err, b.nodes)
				}
				var cpu emu.CPU
				for pc, v := range img {
					cpu.Code[pc] = v
				}
				for x := range 256 {
					for bit := range 2 {
						cpu.Reset()
						cpu.IRAM[0x20] = byte(bit << 2)
						cpu.SetDirect(acc, byte(x))
						for step := 0; int(cpu.PC) != labels["done"]; step++ {
							if step >= 6 {
								t.Fatal("bad branch")
							}
							if err := cpu.Step(); err != nil {
								t.Fatal(err)
							}
						}
						want := first
						if (branch == "JC") == (bit != 0) {
							want = k - first
						}
						if int(cpu.IRAM[4]) != want {
							t.Fatalf("%s A=%d bit=%d got %d want %d", branch, x, bit, cpu.IRAM[4], want)
						}
					}
				}
			}
		}
	}
}

func TestSignMask(t *testing.T) {
	var a Asm
	signMask(&a)
	img, _, _, err := a.Build()
	if err != nil || len(img) != 3 {
		t.Fatal(err, img)
	}
	var cpu emu.CPU
	for pc, v := range img {
		cpu.Code[pc] = v
	}
	for x := range 256 {
		for c := range 2 {
			cpu.Reset()
			cpu.SetDirect(0xd0, byte(c<<7))
			cpu.SetDirect(acc, byte(x))
			for range 2 {
				if err := cpu.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if cpu.Direct(acc) != byte(int8(x)>>7) || cpu.Direct(0xd0)>>7 != byte(x>>7) {
				t.Fatalf("x=%d carry=%d", x, c)
			}
		}
	}
}

func TestConsumeBits(t *testing.T) {
	for _, tc := range []struct {
		name string
		bit  int
		fold bool
	}{
		{"single", 7, true}, {"shared", 7, false}, {"port", 0x90, false}, {"fallthrough", 7, false},
	} {
		var a Asm
		a.Jump("JB", "clear", tc.bit)
		if tc.name == "shared" {
			a.Jump("JNZ", "other")
		}
		if tc.name != "fallthrough" {
			a.Emit("RET")
		}
		a.Label("other")
		a.Label("clear")
		a.Emit("CLRBIT", tc.bit)
		a.Emit("RET")
		consumeBits(&a)
		img, _, _, err := a.Build()
		if err != nil || (img[0] == 0x10) != tc.fold {
			t.Fatal(tc.name, err, img)
		}
		if tc.fold && len(img) != 5 {
			t.Fatal(img)
		}
	}
}

func TestCarryOnlyPreservesRegisterLiveness(t *testing.T) {
	var v byteSet
	v.include(4)
	got, drop := beforeMove(&node{op: opCPLC}, v, byteSet{}, nil)
	if drop || got != v {
		t.Fatal(got)
	}
	for _, op := range []opcode{opADDI, opSUBBI, opMOVAI, opMOVCBIT, opMOVBITC, opMOVAtR0I} {
		if got := liveBefore(&node{op: op, args: []int{5}}, 0); got != 0 {
			t.Errorf("%s treats literal 5 as R5", op)
		}
	}
}

func TestRelaxedComparisons(t *testing.T) {
	for _, tc := range []struct {
		op     string
		args   []int
		opcode byte
	}{
		{"CJNEA", []int{42}, 0xb4}, {"CJNER", []int{3, 42}, 0xbb}, {"JBC", []int{42}, 0x10},
	} {
		for _, gap := range []int{127, 128} {
			var a Asm
			a.Jump(tc.op, "dest", tc.args...)
			a.Label("fall")
			for range gap {
				a.Emit("NOP")
			}
			a.Label("dest")
			a.Emit("RET")
			img, labels, _, err := a.Build()
			if err != nil || img[0] != tc.opcode || img[1] != 42 {
				t.Fatal(tc, err, img)
			}
			var cpu emu.CPU
			for addr, b := range img {
				cpu.Code[addr] = b
			}
			for _, taken := range []bool{true, false} {
				cpu.Reset()
				x := byte(42)
				target := labels["fall"]
				if taken {
					x--
					target = labels["dest"]
				}
				cpu.IRAM[3] = x
				cpu.SetDirect(acc, x)
				cpu.IRAM[0x25] = 0
				if taken {
					cpu.IRAM[0x25] = 4
				}
				for steps := 0; int(cpu.PC) != target; steps++ {
					if steps >= 2 {
						t.Fatal(tc, gap, taken, cpu.PC)
					}
					if err := cpu.Step(); err != nil {
						t.Fatal(err)
					}
				}
				if tc.op == "JBC" && cpu.IRAM[0x25] != 0 {
					t.Fatal("bit still set")
				}
				if tc.op != "JBC" && (cpu.Direct(0xd0)&128 != 0) != taken {
					t.Fatal("bad compare carry")
				}
			}
		}
	}
}

func TestInstructionEffects(t *testing.T) {
	for op := pageSpan + 1; int(op) < len(instructions); op++ {
		if op == opINLINE {
			continue
		}
		if carryBehavior(op) == unknownCarry {
			t.Errorf("missing carry effect for %s", op)
		}
		switch op {
		case opRET, opRETI, opDB, opJMPAtAPlusDPTR, opPUSH, opPOP, opJB, opJNB, opJBC, opCJNEA, opCJNER, opCPL_A:
			// Control boundaries and instructions selected after move analysis.
			continue
		}
		v, _ := beforeMove(&node{op: op, args: []int{2, 3}}, byteSet{}, byteSet{}, nil)
		if v[3] == ^uint64(0) {
			t.Errorf("unclassified byte effects for %s", op)
		}
	}
}

func TestSingleBitBranch(t *testing.T) {
	for _, branch := range []opcode{opJZ, opJNZ} {
		for _, mask := range []int{1, 2, 4, 8, 16, 32, 64, 128, 3} {
			for _, use := range []int{-1, 3, 4} {
				var a Asm
				a.emit(opANLI, mask)
				a.sourceLabel("line")
				a.jump(branch, "taken")
				a.emit(opRET)
				a.Label("taken")
				a.emit(opRET)
				live := make([]byteSet, 7)
				if use >= 0 {
					live[use].include(acc)
				}
				drop := make([]bool, 6)
				a.refs = bindRegisterLabels(a.nodes)
				a.refs.refresh(a.nodes)
				shortenTests(&a, live, drop)
				n := a.nodes[2]
				if use >= 0 || mask == 3 {
					if drop[0] || n.op != branch {
						t.Fatal(a.nodes)
					}
					continue
				}
				if !drop[0] || branch == opJZ && n.op != opJNB || branch == opJNZ && n.op != opJB || 1<<(n.args[0]-acc) != mask {
					t.Fatal(a.nodes)
				}
			}
		}
	}
}

func TestCarryLoads(t *testing.T) {
	for _, src := range []int{3, 0x40, 0xf0} {
		for _, k := range []int{0, 255} {
			var a Asm
			load := opMOVAD
			if src == 3 {
				load = opMOVAR
			}
			a.emit(load, src)
			a.sourceLabel("line")
			a.emit(opADDCI, k)
			live := make([]byteSet, 4)
			if k == 0 {
				live[3].include(acc)
			}
			shortenCarryLoads(&a, live, make([]bool, 3))
			img, _, lst, err := a.Build()
			size := 3
			if src == 3 {
				size = 2
			}
			note := CarryLoadNote
			if k == 255 {
				note = BorrowTestNote
			}
			if err != nil || len(img) != size || !strings.Contains(lst, note) {
				t.Fatal(err, lst)
			}
			var cpu emu.CPU
			for addr, b := range img {
				cpu.Code[addr] = b
			}
			for v := range 256 {
				for c := range 2 {
					cpu.PC = 0
					cpu.SetDirect(0xd0, byte(c<<7))
					cpu.SetDirect(acc, 0xa5)
					cpu.SetDirect(byte(src), byte(v))
					for range 2 {
						if err := cpu.Step(); err != nil {
							t.Fatal(err)
						}
					}
					sum := v + k + c
					if cpu.Direct(byte(src)) != byte(v) || int(cpu.Direct(0xd0)>>7) != sum>>8 || k == 0 && cpu.Direct(acc) != byte(sum) {
						t.Fatalf("v=%d c=%d\n%s", v, c, lst)
					}
				}
			}
		}
	}
}

func TestCarryLoadBarriers(t *testing.T) {
	for _, tc := range []struct {
		src, k      int
		entry, used bool
	}{
		{0x90, 0, false, false}, {acc, 0, false, false}, {0x40, 255, false, true}, {0x40, 0, true, false}, {0x40, 1, false, false},
	} {
		var a Asm
		a.emit(opMOVAD, tc.src)
		if tc.entry {
			a.Label("join")
		} else {
			a.sourceLabel("line")
		}
		a.emit(opADDCI, tc.k)
		live := make([]byteSet, 4)
		if tc.used {
			live[3].include(acc)
		}
		shortenCarryLoads(&a, live, make([]bool, 3))
		if a.nodes[0].op != opMOVAD || a.nodes[2].op != opADDCI {
			t.Fatal(tc, a.nodes)
		}
	}
	for _, used := range []bool{false, true} {
		var a Asm
		a.emit(opCLR_A)
		a.emit(opADDCI, 255)
		live := make([]byteSet, 3)
		if used {
			live[2].include(acc)
		}
		drop := make([]bool, 2)
		shortenCarryLoads(&a, live, drop)
		if drop[0] == used || drop[1] == used {
			t.Fatal(used, drop)
		}
	}
}

func TestWidenedSubtractBorrow(t *testing.T) {
	const prefix = "volatile unsigned a,b; volatile __int24 out; void main(void){ __int24 d=(__int24)a-(__int24)b;"
	for _, tc := range []struct {
		stmt string
		want func(int) int
	}{
		{"out=d;", func(d int) int { return d }},
		{"out=d>>1;", func(d int) int { return d >> 1 }},
		{"if(d<0) out=1; else out=2;", func(d int) int {
			if d < 0 {
				return 1
			}
			return 2
		}},
	} {
		m := buildTestImage(t, prefix+tc.stmt+"}")
		if strings.Contains(tc.stmt, "if") && !strings.Contains(m.out.Listing, " JNC ") && !strings.Contains(m.out.Listing, " JC ") {
			t.Fatalf("expected branch on borrow\n%s", m.out.Listing)
		}
		inputs := []int{0, 1, 127, 128, 255, 256, 32767, 32768, 65534, 65535}
		for _, x := range inputs {
			for _, y := range inputs {
				m.start()
				m.write("a", uint64(x))
				m.write("b", uint64(y))
				m.until("@halt")
				if got, want := m.read("out"), uint64(tc.want(x-y))&0xffffff; got != want {
					t.Fatalf("%s %d-%d: got %x want %x\n%s", tc.stmt, x, y, got, want, m.out.Listing)
				}
			}
		}
	}
}

func TestFarPointerBorrow(t *testing.T) {
	// The byte distance can exceed signed 16 bits before division by the stride.
	m := deviceMachine(t, "efm8lb1", `
 [[djnz51::code_at(4096)]] const unsigned table[24000];
 volatile unsigned x,y;
 volatile __int24 result;
 void main(void) {
     const unsigned *p=table+x, *q=table+y;
     result=p-q;
 }`)
	for _, x := range []int{0, 1, 16384, 23999, 24000} {
		for _, y := range []int{0, 1, 16384, 23999, 24000} {
			m.start()
			m.write("x", uint64(x))
			m.write("y", uint64(y))
			m.until("@halt")
			if got, want := m.read("result"), uint64(x-y)&0xffffff; got != want {
				t.Fatalf("%d-%d: got %x want %x", x, y, got, want)
			}
		}
	}
}

func TestWordBorrowOnWinningGraph(t *testing.T) {
	checkWordArithmetic(t, "volatile unsigned char a,b;volatile int out;void main(void){for(;;){out=(a-b)>>1;}}")
}

func TestWordProductOnWinningGraph(t *testing.T) {
	checkWordArithmetic(t, "volatile unsigned a,out;void main(void){out=a*256u;}")
}

func TestWordQuotientOnWinningGraph(t *testing.T) {
	checkWordArithmetic(t, "volatile unsigned a,out;void main(void){out=a/256u;}")
}

func TestOrderedComparisonOnWinningGraph(t *testing.T) {
	checkWordArithmetic(t, "volatile unsigned a,b;volatile unsigned char out;void main(void){out=a<b;}")
}

func checkWordArithmetic(t *testing.T, src string) {
	t.Helper()
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	m := &searchMemo{deferWordArithmetic: true}
	base, err := m.emitCandidate(p, false, nil, nil, false, nil, 0, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if base.schedule == nil || !base.schedule.wordArithmetic {
		t.Fatal("missing word arithmetic trial")
	}
	plain := m.scheduleVariant(base, false, base.schedule, true, nil, nil)
	got := m.scheduleImage(base, false)
	if got.size() >= plain.size() || got.Map.Stack != plain.Map.Stack {
		t.Fatalf("ordinary %d bytes stack %d, selected %d bytes stack %d", plain.size(), plain.Map.Stack, got.size(), got.Map.Stack)
	}
}

func TestFallthroughCarry(t *testing.T) {
	for _, op := range []opcode{opJC, opJNC, opJZ, opCJNE, opCJNEA, opCJNER} {
		for _, join := range []bool{false, true} {
			var a Asm
			if join {
				a.jump(opJNZ, "middle")
			}
			a.jump(op, "end", 5)
			a.sourceLabel("middle")
			a.emit(opCLR)
			a.emit(opSUBBI, 7)
			a.Label("end")
			a.emit(opRET)
			want := !join && op != opJNC && op != opJZ
			if got := scheduleSharing(&a, nil, byteSet{}); got != want {
				t.Errorf("%s joined=%t changed=%t, want %t", op, join, got, want)
			}
		}
	}
}
