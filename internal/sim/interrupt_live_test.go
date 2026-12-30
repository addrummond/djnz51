package sim

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/mcs51"
)

// Raising TF0 lets the CPU choose an instruction boundary and stack the
// actual return PC. A second interrupt also checks that RETI released the
// interrupt controller's in-service latch.
func TestLiveTimerPreemption(t *testing.T) {
	const src = `
	volatile unsigned char shared;
	volatile unsigned char observed;
	volatile unsigned char ticks;
	volatile unsigned char latched;
	unsigned char advance(unsigned char n) { return n*5+2; }
	void timer(void) {
		volatile unsigned char copy=shared;
		observed = advance(copy);
		++ticks;
	}
	void timer1(void) { volatile unsigned char copy=ticks; latched=copy*3+1; }
	unsigned char foreground(unsigned char n) { return (n+27)*3; }
	unsigned char outer(unsigned char n) { return n+foreground(n); }
	void main(void) {
		while (1) { shared=outer(shared); }
	}
	`
	dir := t.TempDir()
	path := filepath.Join(dir, "irq.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Interrupts: map[int]string{1: "timer", 3: "timer1"}})
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if len(m.Interrupts) != 2 {
		t.Fatal("expected both timer handlers")
	}
	first, second := m.Interrupts[0], m.Interrupts[1]
	if max(first.FrameBase, second.FrameBase) >= min(first.FrameEnd, second.FrameEnd) {
		t.Fatalf("fixture needs overlapping interrupt frames, got %+v", m.Interrupts)
	}
	t.Logf("IRAM %d, stack %d, interrupts %+v", m.RAM, m.Stack, m.Interrupts)
	checkTimers(t, irqCPU{t: t, m: out.Map, cpu: newCPU(out.Image)})
}

func checkTimers(t *testing.T, irq irqCPU) {
	m := irq.m
	stopAt, check, registers := irq.stopAt, irq.check, irq.registers
	var shared, observed byte
	for round := byte(0); round < 3; round++ {
		stopAt(m.Code["foreground"])
		check("shared", shared)
		check("observed", observed)
		check("ticks", round)
		foregroundSP := int(irq.sfr(sp))
		if foregroundSP != m.RAM-1+4 {
			t.Fatalf("SP in foreground = %d, expected two calls above %d", foregroundSP, m.RAM-1)
		}
		irq.write(0x88, 0x20)
		stopAt(0x0b)
		top := int(irq.sfr(sp))
		if top != foregroundSP+2 {
			t.Fatalf("hardware saved %d bytes", top-foregroundSP)
		}
		resume := int(irq.ram(top))<<8 | int(irq.ram(top-1))
		before := registers()
		stopAt(m.Code["timer"])
		// Exercise every promised restore, preserving the selected bank.
		saved := m.Interrupts[0].Saved
		for _, r := range saved {
			value := byte(0xc4)
			if r == 0xd0 {
				value |= irq.sfr(r) & 0x18
			}
			irq.write(byte(r), value)
		}
		stopAt(m.Code["advance"])
		peak := int(irq.sfr(sp))
		if peak != top+len(saved)+4 || peak >= m.RAM+m.Stack {
			t.Fatalf("peak stack %d bytes, map reports %d", peak-m.RAM+1, m.Stack)
		}
		if irq.ram(peak+1) != 0xad {
			t.Fatal("stack guard overwritten")
		}
		stopAt(resume)
		if after := registers(); after != before {
			t.Fatalf("registers changed from %x to %x", before, after)
		}
		if int(irq.sfr(sp)) != foregroundSP {
			t.Fatal("unbalanced interrupt stack")
		}
		observed = shared*5 + 2
		check("shared", shared)
		check("observed", observed)
		check("ticks", round+1)
		shared += (shared + 27) * 3
	}
	stopAt(m.Code["foreground"])
	check("shared", shared)

	// The allocator overlays same-priority handlers. Queue TF1 at the
	// deepest point of timer 0, while ticks still has its old value.
	irq.write(0x88, 0x20)
	stopAt(m.Code["advance"])
	check("ticks", 3)
	irq.write(0x88, 0x80)
	stopAt(0x1b)
	check("ticks", 4)
	check("latched", 0)
	if top := int(irq.sfr(sp)); top != m.RAM-1+4+2 {
		t.Fatalf("timer 1 entered at SP %d, expected only foreground calls and hardware return PC", top)
	}
	stopAt(m.Code["foreground"])
	check("latched", 4*3+1)
	check("shared", shared+(shared+27)*3)
}

const sp = 0x81

type irqCPU struct {
	t   *testing.T
	m   mcs51.Map
	cpu *emu.CPU
}

func (c irqCPU) step(n int) {
	c.t.Helper()
	for range n {
		if err := c.cpu.Step(); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c irqCPU) stopAt(addr int) {
	c.t.Helper()
	for range stepLimit {
		if err := c.cpu.Step(); err != nil {
			c.t.Fatal(err)
		}
		if int(c.cpu.PC) == addr {
			return
		}
	}
	c.t.Fatalf("timed out at PC %#04x waiting for %#04x", c.cpu.PC, addr)
}

func (c irqCPU) write(addr byte, data ...byte) {
	c.t.Helper()
	for i, b := range data {
		c.cpu.SetDirect(addr+byte(i), b)
	}
}

func (c irqCPU) ram(addr int) byte { return c.cpu.IRAM[addr] }

func (c irqCPU) sfr(addr int) byte { return c.cpu.Direct(byte(addr)) }

func (c irqCPU) check(name string, want byte) {
	c.t.Helper()
	addr, ok := c.m.Data[name]
	if !ok {
		c.t.Fatalf("missing direct object %s", name)
	}
	if got := c.ram(addr); got != want {
		c.t.Fatalf("%s=%d, want %d", name, got, want)
	}
}

func (c irqCPU) registers() (r [13]byte) {
	copy(r[:8], c.cpu.IRAM[:8])
	for i, addr := range []int{0xd0, 0xe0, 0xf0, 0x82, 0x83} {
		r[i+8] = c.sfr(addr)
	}
	return r
}

func TestSharedFirmwareRestore(t *testing.T) {
	const src = `
 volatile unsigned char ticks, product;
 [[djnz51::interrupt(1)]] void tick(void) { ++ticks; }
 [[djnz51::interrupt(3)]] void multiply(void) { product=ticks*7; }
 void main(void){while(1){}}
 `
	out, err := mcs51.Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if len(m.Interrupts[0].Saved) >= len(m.Interrupts[1].Saved) {
		t.Fatal(m.Interrupts)
	}
	c := irqCPU{t: t, m: m, cpu: newCPU(out.Image)}
	c.stopAt(m.Code["main"])
	c.write(0xa8, 0x8a)
	for j := 0; j < 256; j++ {
		for r := 0; r < 8; r++ {
			c.write(byte(r), byte(j+17*r))
		}
		c.write(0x82, byte(j), byte(^j))
		c.write(0xe0, byte(j^0x55))
		c.write(0xf0, byte(j^0xaa))
		c.write(0xd0, byte(j)&0xc4)
		for _, irq := range m.Interrupts {
			c.write(0x88, 1<<(irq.Vector+4))
			c.stopAt(irq.Address)
			top := int(c.sfr(sp))
			resume := int(c.ram(top))<<8 | int(c.ram(top-1))
			before := c.registers()
			c.stopAt(resume)
			if after := c.registers(); after != before || int(c.sfr(sp)) != top-2 {
				t.Fatalf("%s: %x became %x", irq.Handler, before, after)
			}
		}
		c.check("ticks", byte(j+1))
		c.check("product", byte((j+1)*7))
	}
}
