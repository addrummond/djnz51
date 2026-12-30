package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

func atomicCPU(out Output) *emu.CPU {
	c := new(emu.CPU)
	c.Reset()
	for addr, b := range out.Image {
		c.Code[addr] = b
	}
	return c
}

// Repeat with the timer becoming pending at every instruction boundary.
// The two fetches must serialize in one of the two possible orders.
func TestAtomicPreemption(t *testing.T) {
	src := atomicSource(t, `
 atomic_uint count=255;
 volatile unsigned int fore,back;
 volatile unsigned char done;
 void tick(void){back=atomic_fetch_add(&count,2);}
 void main(void){fore=atomic_fetch_add(&count,1);done=1;for(;;){}}
 `)
	p := irqProgram(t, src, map[int]string{1: "tick"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	start := atomicCPU(out)
	for j := 0; int(start.PC) != out.Map.Code["main"]; j++ {
		if j > 1000 {
			t.Fatal("main not reached")
		}
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
	}
	word := func(c *emu.CPU, name string) int {
		addr := out.Map.Data[name]
		return int(c.IRAM[addr]) + 256*int(c.IRAM[addr+1])
	}
	var first, second, inside bool
	for j := 0; j < 500; j++ {
		c := *start
		if c.Direct(0xa8)&128 == 0 {
			inside = true
		}
		c.SetDirect(0x88, c.Direct(0x88)|0x20)
		var entries int
		for range 400 {
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
			if c.Interrupt {
				entries++
			}
		}
		a, b := word(&c, "fore"), word(&c, "back")
		first = first || a == 255 && b == 256
		second = second || a == 257 && b == 255
		if !(a == 255 && b == 256 || a == 257 && b == 255) || word(&c, "count") != 258 || entries != 1 || c.Direct(0xa8) != 0x82 {
			t.Fatalf("interrupt at %04x: fore=%d back=%d count=%d IE=%02x entries=%d\n%s", start.PC, a, b, word(&c, "count"), c.Direct(0xa8), entries, out.Listing)
		}
		if start.IRAM[out.Map.Data["done"]] != 0 {
			break
		}
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if !first || !second || !inside {
		t.Fatal("missing interleaving")
	}
}

func TestAtomicPreserveEA(t *testing.T) {
	src := atomicSource(t, `
 atomic_uint value;
 volatile unsigned char done;
 void main(void){unsigned int e=1;atomic_compare_exchange_strong(&value,&e,4);done=1;for(;;){}}
 `)
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "JBC") {
		t.Fatal(out.Listing)
	}
	for _, ie := range []byte{0, 0x80, 0x15, 0x95} {
		c := atomicCPU(out)
		c.SetDirect(0xa8, ie)
		for range 400 {
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if c.Direct(0xa8) != ie || c.IRAM[out.Map.Data["done"]] != 1 {
			t.Fatalf("IE %02x -> %02x", ie, c.Direct(0xa8))
		}
	}
}

// EA can be set inside a handler. The interrupt controller, not EA,
// keeps the other handler out of the shared frame until RETI.
func TestAtomicHandlerPending(t *testing.T) {
	src := atomicSource(t, `
 atomic_uint count=255;
 volatile unsigned int first,second;
 void tick(void){first=atomic_fetch_add(&count,1);}
 void tock(void){second=atomic_fetch_add(&count,2);}
 void main(void){for(;;){}}
 `)
	p := irqProgram(t, src, map[int]string{1: "tick", 3: "tock"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	start := atomicCPU(out)
	step := func(c *emu.CPU) {
		t.Helper()
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for j := 0; int(start.PC) != out.Map.Code["main"]; j++ {
		if j > 1000 {
			t.Fatal("main not reached")
		}
		step(start)
	}
	start.SetDirect(0x88, 0x20)
	for j := 0; !start.Interrupt; j++ {
		if j > 50 {
			t.Fatal("timer 0 not serviced")
		}
		step(start)
	}
	masked, restored := false, false
	for range 500 {
		c := *start
		if c.Direct(0xa8)&128 == 0 {
			masked = true
		} else if masked {
			restored = true
		}
		c.SetDirect(0x88, c.Direct(0x88)|0x80)
		entries, returns := 0, 0
		for range 400 {
			reti := c.Code[c.PC] == 0x32
			step(&c)
			if c.Interrupt {
				if returns != 1 {
					t.Fatalf("nested timer at %04x", start.PC)
				}
				entries++
			} else if reti {
				returns++
			}
		}
		word := func(name string) int { addr := out.Map.Data[name]; return int(c.IRAM[addr]) + 256*int(c.IRAM[addr+1]) }
		if entries != 1 || returns != 2 || word("first") != 255 || word("second") != 256 || word("count") != 258 || c.Direct(0xa8) != 0x8a {
			t.Fatalf("timer at %04x: entries=%d returns=%d first=%d second=%d count=%d IE=%02x", start.PC, entries, returns, word("first"), word("second"), word("count"), c.Direct(0xa8))
		}
		if start.Code[start.PC] == 0x32 {
			if !restored {
				t.Fatal("did not cover masked and restored EA")
			}
			return
		}
		step(start)
	}
	t.Fatal("no RETI")
}

// Both values differ in all four bytes. Injecting a timer request on
// every boundary makes a torn read distinguishable from either value.
func TestAtomicFloatWindows(t *testing.T) {
	src := atomicSource(t, `
 _Atomic(float) value=0x1.2468acp0f;
 volatile float seen;
 volatile unsigned char done;
 void tick(void){seen=atomic_load_explicit(&value,memory_order_acquire);}
 void main(void){atomic_store_explicit(&value,-0x1.579bdcp4f,memory_order_release);done=1;for(;;){}}
 `)
	out, err := compileProgram(irqProgram(t, src, map[int]string{1: "tick"}), false)
	if err != nil {
		t.Fatal(err)
	}
	m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
	m.start()
	before, after := false, false
	var peak, masked uint64
	for j := 0; j < 500; j++ {
		c := m
		c.cpu.SetDirect(0x88, c.cpu.Direct(0x88)|0x20)
		for range 500 {
			if err := c.cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		switch got := c.read("seen"); got {
		case 0x3f923456:
			before = true
		case 0xc1abcdee:
			after = true
		default:
			t.Fatalf("request at %x: torn float %x", m.cpu.PC, got)
		}
		if c.read("value") != 0xc1abcdee || c.cpu.Direct(0xa8) != 0x82 {
			t.Fatal("store or interrupt state lost")
		}
		if m.read("done") != 0 {
			if !before || !after || peak == 0 {
				t.Fatal("missing interleaving")
			}
			t.Logf("%d boundaries, longest masked interval %d clocks", j+1, peak)
			return
		}
		enabled := m.cpu.Direct(0xa8)&128 != 0
		start := m.cpu.Cycles
		if err := m.cpu.Step(); err != nil {
			t.Fatal(err)
		}
		if enabled {
			masked = 0
		} else {
			masked += m.cpu.Cycles - start
			peak = max(peak, masked)
		}
	}
	t.Fatal("foreground stalled")
}

// The interrupt must observe either the zero-initialized object or the
// entire store, including when the target is reached through a projection.
func TestAtomicCompositeWindows(t *testing.T) {
	for name, body := range map[string]string{
		"callback": `
 typedef unsigned (*Fn)(void);
 unsigned first(void){return 0;} unsigned second(void){return 0x1234;}
 _Atomic(Fn) hook=first;
 void tick(void){seen=atomic_load(&hook)();}
 void store(void){atomic_store(&hook,second);}`,
		"row": `
 _Atomic unsigned int a[2][3];
 void tick(void){seen=a[1][1];}
 void store(void){_Atomic unsigned int (*p)[3]=a; p[1][1]=0x1234;}`,
		"member": `
 struct Pair{unsigned char x,y;};
 struct Box{_Atomic(struct Pair) value;}; struct Box box;
 void tick(void){struct Pair p=box.value;seen=((unsigned int)p.x<<8)|p.y;}
 void store(void){struct Pair p={0x12,0x34};box.value=p;}`,
	} {
		t.Run(name, func(t *testing.T) {
			src := atomicSource(t, "volatile unsigned int seen;volatile unsigned char done;\n"+body+`
 void main(void){store();done=1;for(;;){}}
 `)
			out, err := compileProgram(irqProgram(t, src, map[int]string{1: "tick"}), false)
			if err != nil {
				t.Fatal(err)
			}
			m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
			m.start()
			before, after := false, false
			for range 500 {
				c := m
				c.cpu.SetDirect(0x88, c.cpu.Direct(0x88)|0x20)
				for range 800 {
					if err := c.cpu.Step(); err != nil {
						t.Fatal(err)
					}
				}
				switch v := c.read("seen"); v {
				case 0:
					before = true
				case 0x1234:
					after = true
				default:
					t.Fatalf("torn value %x at %x", v, m.cpu.PC)
				}
				if m.read("done") != 0 {
					if !before || !after {
						t.Fatal("missing interleaving")
					}
					return
				}
				if err := m.cpu.Step(); err != nil {
					t.Fatal(err)
				}
			}
			t.Fatal("foreground stalled")
		})
	}
}
