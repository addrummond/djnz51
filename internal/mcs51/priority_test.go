package mcs51

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

// This test-only part has a second priority bit per classic source.
// Vector order is the reverse of priority order.
func TestFourPriorities(t *testing.T) {
	dev, err := target.Parse("classic")
	if err != nil {
		t.Fatal(err)
	}
	dev.Name = "test-four"
	dev.PriorityRegisters = []int{0xb8, 0xb7}
	opts := Options{Target: dev, Interrupts: map[int]string{}, IRQPriorities: map[int]int{}}
	var src strings.Builder
	for level := range 4 {
		name := fmt.Sprintf("handler%d", level)
		opts.Interrupts[3-level] = name
		opts.IRQPriorities[3-level] = level
		fmt.Fprintf(&src, `
 volatile unsigned char result%d;
 void %s(void){
 volatile unsigned char local=%d;
 unsigned char n;
 __asm__("MOV R7,#%d\nMOV P1,#%d\nMOV A,R7":"=a"(n)::"r0","r1","r2","r3","r4","r5","r6");
 result%d=local+n;
 }
 `, level, name, level+1, level+11, level+1, level)
	}
	src.WriteString("void main(void){for(;;){}}")
	units := []ir.Unit{{Name: "priorities.c", Source: []byte(src.String())}}
	out, err := (buildCache{}).measure(units, opts)
	if err != nil {
		t.Fatal(err)
	}
	checkFourLevels(t, out)
	// Include the case where the highest priority has to switch from
	// bank 3 back to bank 0 and save the foreground registers itself.
	p := irqProgram(t, src.String(), opts.Interrupts)
	p.IRQPriorities = opts.IRQPriorities
	memo := &searchMemo{target: dev}
	forced, err := memo.emitBanked(p, false, nil, nil, false, nil, 0, true, 0, bankPlan{0: 1, 1: 2, 2: 3})
	if err != nil {
		t.Fatal(err)
	}
	checkFourLevels(t, forced)
	opts.IRQPriorities[0] = 4
	if _, err := (buildCache{}).measure(units, opts); err == nil {
		t.Fatal("accepted priority beyond target range")
	}
}

func checkFourLevels(t *testing.T, out Output) {
	t.Helper()
	m := out.Map
	t.Logf("%d bytes, %d stack, %+v", len(out.Image), m.Stack, m.Interrupts)
	end, stack := m.Placement.DirectEnd, m.HelperStack
	var banks [4]bool
	for level := range 4 {
		irq := m.Interrupts[3-level]
		if irq.Priority != level || irq.FrameBase < end || irq.FrameEnd <= irq.FrameBase || banks[irq.Bank] {
			t.Fatal("invalid priority allocation", irq)
		}
		banks[irq.Bank] = true
		end = irq.FrameEnd
		stack += irq.Stack
	}
	if m.Stack != stack {
		t.Fatal("wrong total stack", m.Stack, stack)
	}
	c := atomicCPU(out)
	c.Target = m.Device()
	until := func(done func() bool) {
		t.Helper()
		for range 500 {
			if done() {
				return
			}
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
			if int(c.Direct(0x81)) >= max(m.StackBase, m.RAM)+m.Stack {
				t.Fatal("stack overflow")
			}
		}
		t.Fatalf("timeout at %04x", c.PC)
	}
	until(func() bool { return int(c.PC) == m.Code["main"] })
	if c.Direct(0xb8) != 5 || c.Direct(0xb7) != 3 {
		t.Fatal("priority masks", c.Direct(0xb8), c.Direct(0xb7))
	}
	for i := range 8 {
		c.IRAM[i] = byte(0xa0 + i)
	}
	initial := c.IRAM
	sp := c.Direct(0x81)
	for level, flag := range []byte{0x80, 0x08, 0x20, 0x02} {
		c.SetDirect(0x88, c.Direct(0x88)|flag)
		until(func() bool { return c.Direct(0x90) == byte(level+1) })
		if int(c.Direct(0xd0)>>3&3) != m.Interrupts[3-level].Bank {
			t.Fatal("wrong live bank at level", level)
		}
	}
	until(func() bool { return c.Direct(0x81) == sp })
	if !slices.Equal(c.IRAM[:8], initial[:8]) || c.Direct(0xd0)&24 != 0 {
		t.Fatal("foreground not restored")
	}
	for i := range 4 {
		if got := c.IRAM[m.Data[fmt.Sprintf("result%d", i)]]; int(got) != 12+2*i {
			t.Fatalf("handler %d result %d", i, got)
		}
	}
}

func TestPriorityProfileLimits(t *testing.T) {
	units := []ir.Unit{{Name: "irq.c", Source: []byte("[[djnz51::interrupt(1,3)]] void tick(){} void main(){}")}}
	for _, name := range []string{"classic", "efm8sb1"} {
		dev, err := target.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (buildCache{}).measure(units, Options{Target: dev}); err == nil || !strings.Contains(err.Error(), dev.Name) {
			t.Fatalf("%s priority error: %v", name, err)
		}
		dev.PriorityRegisters = []int{0xb8, 0xb7}
		out, err := (buildCache{}).measure(units, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		if out.Map.Interrupts[0].Priority != 3 || out.Map.Stack != 19 {
			t.Fatal("empty priorities consumed stack", out.Map.Interrupts, out.Map.Stack)
		}
	}
}
