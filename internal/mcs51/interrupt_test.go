package mcs51

import (
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func irqProgram(t *testing.T, src string, vectors map[int]string) *ir.Program {
	t.Helper()
	p, err := ir.ParseUnitsWithInterrupts([]ir.Unit{{Name: "timer.c", Source: []byte(src)}}, vectors)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInterruptVectors(t *testing.T) {
	p := irqProgram(t, `
 void ex0(){} void ex1(){} void t0(){} void t1(){} void serial(){}
 void main(){}
 `, map[int]string{4: "serial", 1: "t0", 2: "ex1", 0: "ex0", 3: "t1"})
	for _, trial := range []bool{false, true} {
		out, err := compileProgram(p, trial)
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		if len(m.Interrupts) != 5 || m.Stack != 19 || !reflect.DeepEqual(m.StackPath, []string{"main", "ex0"}) {
			t.Fatalf("stack %d path %v", m.Stack, m.StackPath)
		}
		expect := func(at int, want ...byte) {
			t.Helper()
			for k, b := range want {
				v, ok := out.Image[uint32(at+k)]
				if !ok || v != b {
					t.Fatalf("%04x: got %02x, want %02x", at+k, v, b)
				}
			}
		}
		start := 0x26
		if trial {
			start = 0x800
		}
		expect(0, 2, byte(start>>8), byte(start))
		expect(start, 0x75, 0x81, 7, 0xd2, 0x88, 0xd2, 0x8a, 0x75, 0xb8, 0, 0x75, 0xa8, 0x9f)
		for v, addr := range []int{3, 11, 19, 27, 35} {
			irq := m.Interrupts[v]
			if irq.Vector != v || irq.Address != addr || irq.Stack != 17 || irq.Handler != p.Interrupts[v] {
				t.Fatal(irq)
			}
			wrapper := m.Code["@irq."+irq.Handler]
			handler := m.Code[irq.Handler]
			expect(addr, 2, byte(wrapper>>8), byte(wrapper))
			expect(wrapper, 0xc0, 0xd0, 0xc0, 0xe0)
			call := wrapper + 4
			if v == 4 {
				expect(call, 0xc2, 0x98, 0xc2, 0x99)
				call += 4
			}
			expect(call, 0x11|byte(handler>>3)&0xe0, byte(handler))
			expect(call+2, 0xd0, 0xe0, 0xd0, 0xd0, 0x32)
		}
	}
}

func TestInterruptPressure(t *testing.T) {
	// Bank zero plus a 103-byte buffer leaves exactly 17 bytes for
	// the hardware PC, 13 register saves and the wrapper's return PC.
	p := irqProgram(t, "unsigned char buf[103]; void tick(){} void main(){while(true){}}", map[int]string{1: "tick"})
	out, err := compilePlaced(p, false, map[string]string{"buf": "DATA"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.RAM+out.Map.Stack != 128 {
		t.Fatal(out.Map)
	}
	p = irqProgram(t, "unsigned char buf[104]; void tick(){} void main(){while(true){}}", map[int]string{1: "tick"})
	if _, err = compilePlaced(p, false, map[string]string{"buf": "DATA"}); err == nil {
		t.Fatal("stack overflow accepted")
	}
	out, err = compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Locations["buf"].Space == place.DATA || out.Map.RAM+out.Map.Stack > 128 {
		t.Fatal(out.Map)
	}
}

func TestInterruptFrameAudit(t *testing.T) {
	p := irqProgram(t, `
 volatile unsigned char value;
 unsigned char fg(unsigned char n){volatile unsigned char copy=n;return copy*3;}
 unsigned char bg(unsigned char n){volatile unsigned char copy=n;return copy*5;}
 void tick(){value=bg(value);}
 void pulse(){value=value*7;}
 void main(){while(true){value=fg(value);}}
 `, map[int]string{1: "tick", 3: "pulse"})
	m, _, _, err := layout(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Frames["fg"] == 0 || m.Frames["bg"] == 0 || m.FrameBase["tick"] != m.FrameBase["pulse"] ||
		m.FrameBase["tick"] < m.FrameBase["fg"]+m.Frames["fg"] || m.Stack != 21 {
		t.Fatal(m)
	}
	m.Stack--
	if err := checkPreemption(p, m); err == nil {
		t.Fatal("short stack passed audit")
	}
	m.Stack++
	m.FrameBase["tick"] = m.FrameBase["fg"]
	m.Interrupts[0].FrameBase = m.FrameBase["tick"]
	if err := checkPreemption(p, m); err == nil || !strings.Contains(err.Error(), "unsafe interrupt frame") {
		t.Fatal(err)
	}
}

func TestInterruptInlining(t *testing.T) {
	p := irqProgram(t, "volatile char ticks; void update(){++ticks;} void tick(){update();} void main(){while(true){}}", map[int]string{1: "tick"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Stack != 17 || strings.Contains(out.Listing, "CALL update") {
		t.Fatalf("unexpected handler layout %+v", out.Map)
	}
}

func TestSharedHelperPreemption(t *testing.T) {
	p := irqProgram(t, `
 volatile unsigned char fore,back,done;
 unsigned char helper(unsigned char x){
    volatile unsigned char buf[2];
    buf[0]=x;
    buf[1]=x+3;
    return buf[0]+buf[1];
 }
 void tick(){back=helper(29);}
 void main(){fore=helper(7);done=1;for(;;){}}
 `, map[int]string{1: "tick"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	start := atomicCPU(out)
	for range 1000 {
		if int(start.PC) == out.Map.Code["main"] {
			break
		}
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for range 500 {
		c := *start
		c.SetDirect(0x88, c.Direct(0x88)|0x20)
		for range 400 {
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if c.IRAM[out.Map.Data["fore"]] != 17 || c.IRAM[out.Map.Data["back"]] != 61 {
			t.Fatalf("overlapping frames at PC %04x\n%s", start.PC, out.Listing)
		}
		if start.IRAM[out.Map.Data["done"]] != 0 {
			return
		}
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("main did not finish")
}
