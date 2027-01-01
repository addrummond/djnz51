package mcs51

import (
	"strings"
	"testing"
)

const bankStores = `
 volatile unsigned char a;
 volatile unsigned char buf[8];
 void main(void){
  a=17; a++;
  buf[0]=1;buf[1]=2;buf[2]=3;buf[3]=4;
  buf[4]=5;buf[5]=6;buf[6]=7;buf[7]=8;
  for(;;){}
 }
`

func TestBankSlotsWithCompactArithmetic(t *testing.T) {
	p := irqProgram(t, `
	volatile unsigned input, output;
	volatile unsigned char counter = 7;
	void tick(void) {
		counter++; counter++; counter++;
	}
	void main(void) {
		output = input / 256u;
		for (;;) {}
	}`, map[int]string{1: "tick"})
	memo := &searchMemo{deferWordArithmetic: true}
	base, err := memo.emitBanked(p, false, nil, nil, false, nil, 0, true, 0, bankPlan{0: 1})
	if err != nil {
		t.Fatal(err)
	}
	var uses bankOptions
	memo.scheduleVariant(base, false, base.schedule, true, &uses, nil)
	if len(uses.slots) == 0 || !base.schedule.wordArithmetic {
		t.Fatal("missing arithmetic or interrupt bank trial")
	}
	plain := memo.scheduleVariant(base, false, base.schedule, false, nil, nil)
	banked := memo.scheduleVariant(base, false, base.schedule, true, nil, &uses)
	got := memo.scheduleImage(base, false)
	if got.size() >= min(plain.size(), banked.size()) || got.Map.RAM >= plain.Map.RAM {
		t.Fatalf("arithmetic %d/%d, bank %d/%d, combined %d/%d flash/RAM", plain.size(), plain.Map.RAM,
			banked.size(), banked.Map.RAM, got.size(), got.Map.RAM)
	}
	addr := got.Map.BankBytes["counter"]
	if addr < 8 || addr >= 16 || addr != got.Map.Data["counter"] {
		t.Fatal(got.Map.BankBytes)
	}
	// Interrupt the foreground load, division and store at every boundary.
	m := imageMachine{t: t, out: got, cpu: *atomicCPU(got)}
	m.start()
	m.write("input", 0xabcd)
	m.write("output", 0xffff)
	for step := range 32 {
		run := m
		run.cpu.SetDirect(0x88, 0x20)
		for range 100 {
			if err := run.cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if run.read("output") != 0xab || run.cpu.IRAM[addr] != 10 || run.cpu.Direct(0xd0)&24 != 0 {
			t.Fatalf("interrupt at step %d: output=%x counter=%d PSW=%x", step,
				run.read("output"), run.cpu.IRAM[addr], run.cpu.Direct(0xd0))
		}
		if m.read("output") == 0xab {
			return
		}
		if err := m.cpu.Step(); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("foreground store did not complete")
}

func TestBankSlotRecheckedAfterLowering(t *testing.T) {
	p := irqProgram(t, "void tick(void){} void main(void){}", map[int]string{1: "tick"})
	m := Map{Interrupts: []Interrupt{{Handler: "tick", Bank: 1}}}
	use := &bankOptions{slots: map[string]int{"counter": 8}}
	var ordinary, compact Asm
	ordinary.Label("tick")
	ordinary.emit(opMOVAD, 8)
	compact.Label("tick")
	compact.emit(opMOVAAtR0)
	if applyBankUse(p, m, bankPlan{0: 1}, use, &ordinary, &compact) {
		t.Fatal("accepted slot in R0 used by the alternative sequence")
	}
	if !applyBankUse(p, m, bankPlan{0: 1}, use, &ordinary) {
		t.Fatal("rejected idle R0")
	}
}

func TestBankStores(t *testing.T) {
	out, err := Compile([]byte(bankStores), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Data["buf"] != 8 || !strings.Contains(out.Listing, "SETBIT [211]") {
		t.Fatalf("%v\n%s", out.Map.Data, out.Listing)
	}
	c := atomicCPU(out)
	for range 200 {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for j := range 8 {
		if c.IRAM[8+j] != byte(j+1) {
			t.Fatal(c.IRAM[:20])
		}
	}
	if c.Direct(0xd0)&24 != 0 || c.IRAM[out.Map.Data["a"]] != 18 {
		t.Fatal("bank restore")
	}
}

func TestInterruptBankBytes(t *testing.T) {
	p := irqProgram(t, bankStores+`
 volatile unsigned char counter=7;
 void tick(){
 __asm__("MOV R0,#42\nMOV R2,#45\nMOV R3,#55");
 counter++;counter++;counter++;
 }
 `, map[int]string{1: "tick"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out.Map.Data, out.Map.BankBytes)
	addr := out.Map.BankBytes["counter"]
	if addr < 8 || addr >= 16 || addr == 8 || addr == 10 || addr == 11 || out.Map.Data["counter"] != addr || !strings.Contains(out.Listing, "SETBIT [212]") {
		t.Fatal(out.Listing)
	}
	start := atomicCPU(out)
	seen := 0
	for range 100 {
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
		if start.Direct(0xd0)&24 != 16 {
			continue
		}
		seen++
		c := *start
		c.SetDirect(0x88, 0x20)
		for range 200 {
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		for j := range 8 {
			if c.IRAM[16+j] != byte(j+1) {
				t.Fatal(c.IRAM[:30])
			}
		}
		if c.Direct(0xd0)&24 != 0 || c.IRAM[addr] != 10 || c.IRAM[out.Map.Data["a"]] != 18 {
			t.Fatal(c.IRAM[:30])
		}
	}
	if seen != 9 {
		t.Fatal(seen)
	}
}

// Source markers may separate stores. Entering the middle of a banked
// sequence would skip the PSW update, so a real target ends the run.
func TestBankStoreBoundaries(t *testing.T) {
	var a Asm
	for i := range 8 {
		if i == 2 {
			a.sourceLabel("source")
		}
		if i == 4 {
			a.sourceLabel("target")
		}
		a.emit(opMOVDI, 24+i, i)
	}
	a.jump(opSJMP, "target")
	bindRegisterLabels(a.nodes)
	if _, n := storeRun(a.nodes, 0, 24); n != 4 {
		t.Fatalf("crossed branch target: %d stores", n)
	}
	a.nodes[1].extra = &nodeExtra{fixup: &codeFixup{}}
	if _, n := storeRun(a.nodes, 0, 24); n != 1 {
		t.Fatal("crossed code relocation")
	}
}

func TestBankThreeStores(t *testing.T) {
	var a Asm
	for i := range 8 {
		a.emit(opMOVDA, 24+i)
	}
	insertBankRuns(&a, []bankRun{{0, 8, 24}})
	image, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(image) != 14 {
		t.Fatalf("got %d bytes", len(image))
	}
	c := atomicCPU(Output{Image: image})
	c.SetDirect(0xe0, 0x66)
	c.SetDirect(0xd0, 0xe4)
	for range 10 {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if c.Direct(0xd0) != 0xe4 {
		t.Fatalf("PSW %02x", c.Direct(0xd0))
	}
	for i := range 8 {
		if c.IRAM[24+i] != 0x66 {
			t.Fatal(c.IRAM[:32])
		}
	}
}

func TestScheduledBankWindowReuse(t *testing.T) {
	p := irqProgram(t, strings.Replace(bankStores, "a=17; a++;", "", 1), nil)
	memo := &searchMemo{stats: NewBuildStats()}
	base, err := memo.emitBanked(p, false, nil, nil, false, nil, 0, true, 0, bankPlan{})
	if err != nil {
		t.Fatal(err)
	}
	plan := base.schedule
	var uses bankOptions
	var window windowTrial
	memo.scheduleWithWindow(base, false, plan, plan.wordArithmetic, &uses, nil, &window)
	if !uses.windows || window.link == nil {
		t.Fatal("missing scheduled store window")
	}
	before := memo.stats.candidates.Load()
	use := &bankOptions{windows: true}
	got := memo.scheduleWithWindow(base, false, plan, plan.wordArithmetic, nil, use, &window)
	if window.link != nil || memo.stats.candidates.Load() != before {
		t.Fatal("window did not consume the scheduled instructions")
	}
	want := memo.scheduleVariant(base, false, plan, plan.wordArithmetic, nil, use)
	if want.size() >= base.size() {
		t.Fatal("window should shorten the store sequence")
	}
	compareArtifacts(t, got, want)
}

func TestParallelScheduledBanks(t *testing.T) {
	p := irqProgram(t, bankStores, nil)
	run := func(workers int) Output {
		m := &searchMemo{slots: make(chan struct{}, workers-1)}
		base, err := m.emitBanked(p, false, nil, nil, false, nil, 0, true, 0, bankPlan{})
		if err != nil {
			t.Fatal(err)
		}
		out := m.scheduleImage(base, false)
		if len(m.slots) != 0 {
			t.Fatal("unfinished scheduling trial")
		}
		return out
	}
	serial := run(1)
	for _, workers := range []int{2, 4, 8} {
		compareArtifacts(t, run(workers), serial)
	}
}
