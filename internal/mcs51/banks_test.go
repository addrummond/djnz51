package mcs51

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

func TestNestedBanks(t *testing.T) {
	// Reverse vector and priority order. Both handlers need working
	// registers, a private frame, and an indivisible update to shared RAM.
	const src = `
 atomic_uint count=255;
 volatile unsigned int slowOld,fastOld;
 volatile unsigned char slowResult,fastResult,input=13;
 unsigned char mix(unsigned char n){
 __asm__("MOV R7,#37\nMOV A,%0\nADD A,R7\nMOV %0,A\nINC %0" : "+r"(n) :: "a","r3","r4","r5");
 __asm__("MOVX @%2,A\nCLR A\nMOVX A,@%2\nADD A,%1" : "+a"(n) : "d"(11),"p"(0x23));
 return n;
 }
 SLOW void slow(void){
 volatile unsigned char local=input;
 slowOld=atomic_fetch_add(&count,1);
 slowResult=mix(local);
 }
 FAST void fast(void){
 volatile unsigned char local=input+1;
 __asm__("MOV R0,#0\nMOV R7,#19\nMOV A,%0\nADD A,R7\nMOV %0,A" : "+r"(local) :: "a","r3","r4","r5");
 fastOld=atomic_fetch_add(&count,2);
 fastResult=local;
 }
 void main(void){for(;;){}}
 `
	for _, fw := range []bool{false, true} {
		slow, fast := "", ""
		vectors := map[int]string{1: "fast", 3: "slow"}
		if fw {
			slow, fast = "[[djnz51::interrupt(3)]]", "[[djnz51::interrupt(1,1)]]"
			vectors = nil
		}
		text := strings.NewReplacer("SLOW", slow, "FAST", fast).Replace(src)
		p := irqProgram(t, atomicSource(t, text), vectors)
		if !fw {
			p.IRQPriorities = map[int]int{1: 1}
		}
		auto, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("firmware=%t automatic %d bytes %+v", fw, len(auto.Image), auto.Map.Interrupts)
		if auto.Map.Interrupts[0].Bank != 2 || auto.Map.Interrupts[1].Bank != 1 {
			t.Fatal("expected two dedicated banks")
		}
		exerciseNested(t, auto)
		for _, plan := range []bankPlan{{}, {0: 1}, {1: 1}, {0: 1, 1: 2}} {
			t.Run(fmt.Sprintf("firmware=%t/banks=%v", fw, plan), func(t *testing.T) {
				out, err := new(searchMemo).emitBanked(p, false, nil, nil, false, nil, 0, true, 0, plan)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%d bytes", len(out.Image))
				exerciseNested(t, out)
			})
		}
	}
}

func exerciseNested(t *testing.T, out Output) {
	t.Helper()
	m := out.Map
	hi, lo := m.Interrupts[0], m.Interrupts[1]
	if hi.Priority != 1 || lo.Priority != 0 || hi.FrameBase < lo.FrameEnd || m.Stack != hi.Stack+lo.Stack+m.HelperStack || !slices.Contains(m.StackPath, "fast") {
		t.Fatalf("bad layout %+v", m.Interrupts)
	}
	for _, irq := range m.Interrupts {
		if irq.Bank != 0 && slices.ContainsFunc(irq.Saved, func(r int) bool { return r < 8 }) {
			t.Fatal(irq)
		}
	}
	start := atomicCPU(out)
	step := func(c *emu.CPU) {
		t.Helper()
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for j := 0; int(start.PC) != m.Code["main"]; j++ {
		if j > 1000 {
			t.Fatal("startup timeout")
		}
		step(start)
	}
	if hi.FirmwareManaged {
		if start.Direct(0xb8) != 0 || start.Direct(0xa8) != 0 {
			t.Fatal("unexpected interrupt setup")
		}
		start.SetDirect(0xb8, 2)
		start.SetDirect(0xa8, 0x8a)
	}
	if start.Direct(0xb8) != 2 || start.Direct(0xa8) != 0x8a {
		t.Fatal("wrong startup priority")
	}
	for i := range 8 {
		start.IRAM[i] = byte(0xa0 + i)
	}
	start.SetDirect(0xa0, 0) // P2 supplies the high address byte for MOVX @Ri.
	initial := start.IRAM
	sp := start.Direct(0x81)
	start.SetDirect(0x88, 0x80)
	for j := 0; !start.Interrupt; j++ {
		if j > 10 {
			t.Fatal("no low interrupt")
		}
		step(start)
	}
	var nested, before, after, masked bool
	for range 500 {
		c := *start
		if c.Direct(0xa8)&128 == 0 {
			masked = true
		}
		c.SetDirect(0x88, c.Direct(0x88)|0x20)
		entries, returns := 0, 0
		for range 600 {
			reti := c.Code[c.PC] == 0x32
			step(&c)
			if int(c.Direct(0x81)) > int(sp)+m.Stack {
				t.Fatal("stack overflow")
			}
			if c.Interrupt {
				entries++
				nested = nested || returns == 0
			} else if reti {
				returns++
			}
			if returns == 2 {
				break
			}
		}
		word := func(name string) int { a := m.Data[name]; return int(c.IRAM[a]) + 256*int(c.IRAM[a+1]) }
		a, b := word("slowOld"), word("fastOld")
		before = before || a == 257 && b == 255
		after = after || a == 255 && b == 256
		serialized := a == 257 && b == 255 || a == 255 && b == 256
		results := c.IRAM[m.Data["slowResult"]] == 62 && c.IRAM[m.Data["fastResult"]] == 33 && c.XRAM[0x23] == 51
		restored := c.Direct(0xd0)&24 == 0 && c.Direct(0x81) == sp && c.Direct(0xa8) == 0x8a && slices.Equal(c.IRAM[:8], initial[:8])
		if entries != 1 || returns != 2 || !serialized || word("count") != 258 || !results || !restored {
			t.Fatalf("preempt %04x: entries %d returns %d old=%d,%d count=%d results=%d,%d PSW=%02x SP=%d R=%x\n%s", start.PC, entries, returns, a, b, word("count"), c.IRAM[m.Data["slowResult"]], c.IRAM[m.Data["fastResult"]], c.Direct(0xd0), c.Direct(0x81), c.IRAM[:8], out.Listing)
		}
		if start.Code[start.PC] == 0x32 {
			if !nested || !before || !after || !masked {
				t.Fatal("missing preemption coverage")
			}
			return
		}
		step(start)
	}
	t.Fatal("low handler did not return")
}

func TestPriorityFrameAudit(t *testing.T) {
	p := irqProgram(t, `
 volatile unsigned char input,output;
 [[djnz51::interrupt(3,0)]] void low(){volatile unsigned char a=input;output=a;}
 [[djnz51::interrupt(1,1)]] void high(){volatile unsigned char b=input;output=b;}
 [[djnz51::interrupt(4)]] void other(){volatile unsigned char c=input;output=c;}
 void main(){for(;;){}}
 `, nil)
	m, _, _, err := layout(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.FrameBase["low"] != m.FrameBase["other"] || m.FrameBase["high"] <= m.FrameBase["low"] || m.Stack != 34 {
		t.Fatal(m.Interrupts)
	}
	m.Stack--
	if checkPreemption(p, m) == nil {
		t.Fatal("short nested stack accepted")
	}
	m.Stack++
	m.Interrupts[0].FrameBase = m.FrameBase["low"]
	m.FrameBase["high"] = m.FrameBase["low"]
	m.Interrupts[0].FrameEnd = m.FrameBase["high"] + m.Frames["high"]
	if checkPreemption(p, m) == nil {
		t.Fatal("overlapping priorities accepted")
	}
	for _, level := range []string{"2", "-1"} {
		if _, err := Compile([]byte("[[djnz51::interrupt(1,"+level+")]] void tick(){} void main(){}"), false); err == nil {
			t.Fatal("accepted priority", level)
		}
	}
}

func TestBankFallback(t *testing.T) {
	const src = `
 [[djnz51::data]] volatile unsigned char buf[113];
 [[djnz51::interrupt(1)]] void tick(){__asm__("MOV R0,#1\nMOV R1,#2\nMOV R2,#3\nMOV R3,#4");buf[1]=buf[0];}
 void main(){for(;;){}}
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	irq := out.Map.Interrupts[0]
	if irq.Bank != 0 || out.Map.StackBase < 128 || !slices.Contains(irq.Saved, 3) {
		t.Fatal(irq)
	}
}

func TestAssemblyPSWOutput(t *testing.T) {
	out, err := Compile([]byte(`
 [[djnz51::sfr(0xd0)]] volatile unsigned char flags;
 [[djnz51::interrupt(1)]] void tick(){
 __asm__("CLR A" : "=a"(flags) :: "r0","r1","r2","r3","r4","r5","r6","r7");
 }
 void main(){for(;;){}}
 `), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Interrupts[0].Bank != 0 {
		t.Fatal("PSW output invalidates bank selection")
	}
}
