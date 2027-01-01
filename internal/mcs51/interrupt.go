package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

// Interrupt describes one preemption context. Stack includes the hardware
// return PC, register saves, wrapper or helper return PC and handler calls.
type Interrupt struct {
	Location            string `json:",omitempty"`
	Saved               []int  `json:",omitempty"` // Direct addresses pushed at entry, in order.
	Vector, Address     int
	Priority, Bank      int
	FirmwareManaged     bool
	Handler             string
	FrameBase, FrameEnd int
	Stack               int
	StackPath           []string
}

// Save PSW first and restore it last so the bank and arithmetic flags
// survive an interrupted expression.
var savedRegisters = [...]int{0xd0, 0xe0, 0xf0, 0x82, 0x83, 0, 1, 2, 3, 4, 5, 6, 7}

func checkPriorities(p *ir.Program, dev target.Profile) error {
	for _, v := range slices.Sorted(maps.Keys(p.IRQPriorities)) {
		level := p.IRQPriorities[v]
		if p.Interrupts[v] == "" {
			return fmt.Errorf("priority without a handler for interrupt vector %d", v)
		}
		if level < 0 || level >= dev.PriorityLevels() {
			name := dev.Name
			if name == "" {
				name = "classic"
			}
			return fmt.Errorf("interrupt priority %d for vector %d outside %s range 0..%d", level, v, name, dev.PriorityLevels()-1)
		}
	}
	return nil
}

func enableInterrupts(a *Asm, irqs []Interrupt, dev target.Profile) {
	if len(irqs) == 0 {
		return
	}
	mask := 0x80
	for _, irq := range irqs {
		mask |= 1 << irq.Vector

		if irq.Vector == 0 || irq.Vector == 2 {
			a.emit(opSETBIT, 0x88+irq.Vector) // IT0 or IT1, falling edge
		}
	}
	// Configure every priority bit before enabling delivery.
	for bit, addr := range dev.PrioritySFRs() {
		ip := 0
		for _, irq := range irqs {
			ip |= (irq.Priority >> bit & 1) << irq.Vector
		}
		if bit == 1 && dev.PagedFamily() != nil {
			// IPH shares its address with P1MDIN. Startup runs on page zero.
			a.emit(opMOVDI, 0xa7, 0x10)
			a.emit(opMOVDI, addr, ip)
			a.emit(opMOVDI, 0xa7, 0)
		} else {
			a.emit(opMOVDI, addr, ip)
		}
	}
	a.emit(opMOVDI, 0xa8, mask)
}

func emitInterrupt(a *Asm, irq Interrupt) {
	a.Label("@irq." + irq.Handler)
	interruptSave(a)
	if irq.Vector == 4 && !irq.FirmwareManaged {
		// UART receive and transmit share one notification. The CPU does
		// not acknowledge either flag on vector entry.
		a.emit(opCLRBIT, 0x98)
		a.emit(opCLRBIT, 0x99)
	}
	a.jump(opLCALL, irq.Handler)
	interruptReturn(a)
}

func interruptReturn(a *Asm) {
	for j := len(savedRegisters) - 1; j >= 0; j-- {
		a.emit(opPOP, savedRegisters[j])
	}
	a.emit(opRETI)
}

// Recompute the peak call depth from the leaves, independently of the
// allocator's traversal. A handler may arrive at any foreground depth.
func checkPreemption(p *ir.Program, m Map) error {
	if len(m.Interrupts) != len(p.Interrupts) {
		return fmt.Errorf("missing interrupt context")
	}
	calls := map[string][]string{}
	shared := map[string]bool{}
	for _, f := range p.Funcs {
		if f.SharedFrame {
			shared[f.Name] = true
			s := m.Scheduler
			if s == nil || m.FrameBase[f.Name] < s.Remaining-s.SharedBytes || m.FrameBase[f.Name]+m.Frames[f.Name] > s.Remaining {
				return fmt.Errorf("invalid shared frame for %s", f.Name)
			}
		}
		for _, i := range f.Code {
			if i.Op == ir.OpCall {
				calls[f.Name] = append(calls[f.Name], i.Name)
			}
		}
	}
	for name := range shared {
		for _, child := range calls[name] {
			if !shared[child] {
				return fmt.Errorf("shared function %s calls private %s", name, child)
			}
		}
	}
	type peak struct{ end, stack int }
	memo := map[string]peak{}
	var measure func(string) peak
	measure = func(name string) peak {
		if v, ok := memo[name]; ok {
			return v
		}
		v := peak{m.FrameBase[name] + m.Frames[name], 0}
		for _, c := range calls[name] {
			child := measure(c)
			if !shared[c] {
				v.end = max(v.end, child.end)
			}
			v.stack = max(v.stack, 2+child.stack)
		}
		memo[name] = v
		return v
	}
	main := measure("main")
	if m.MainReturns {
		main.stack += 2
	}
	if s := m.Scheduler; s != nil {
		if len(s.Slots) != len(p.ThreadRoots)+1 {
			return fmt.Errorf("missing thread context")
		}
		end := m.Placement.ExternalEnd
		if s.Exchange {
			if len(s.Slots) != 2 || s.Slots[0].XDATA != s.Slots[1].XDATA {
				return fmt.Errorf("invalid suspended thread image")
			}
			end -= max(s.Slots[0].Bytes, s.Slots[1].Bytes)
		}
		for j := len(s.Slots) - 1; j >= 0; j-- {
			slot := s.Slots[j]
			if !s.Exchange {
				end -= slot.Bytes
			}
			if slot.XDATA != end || slot.XDATA < 0 {
				return fmt.Errorf("invalid stack image for %s", slot.Root)
			}
		}
		for _, slot := range s.Slots {
			h := measure(slot.Root)
			if p.SwapThreadFrames && slot.FrameBase != s.Remaining-s.SharedBytes {
				return fmt.Errorf("invalid swapped frame base for %s", slot.Root)
			}
			if slot.Root != "main" {
				if !p.SwapThreadFrames && m.FrameBase[slot.Root] < main.end {
					return fmt.Errorf("overlapping thread frame for %s", slot.Root)
				}
				main.end = max(main.end, h.end)
				main.stack = max(main.stack, h.stack)
			} else if m.MainReturns {
				h.stack += 2
			}
			imageBytes := 1 + s.SharedBytes
			if !s.Resident {
				imageBytes += h.stack + switchBytes
			}
			if slot.FrameBase != m.FrameBase[slot.Root] || slot.FrameEnd != h.end || slot.CallBytes != h.stack || slot.Bytes != imageBytes {
				return fmt.Errorf("unsafe thread stack bound for %s", slot.Root)
			}
		}
		if p.SwapThreadFrames {
			if s.Remaining-s.SharedBytes != m.Placement.DirectEnd || len(shared) > 0 {
				return fmt.Errorf("invalid private frame overlay")
			}
		} else {
			main.end += s.SharedBytes
		}
		if main.end != s.Remaining || s.Busy != main.end+1 {
			return fmt.Errorf("overlapping scheduler state")
		}
		main.stack += switchBytes
		main.end += 2
	}
	// Verify each priority against the full extent of every suspended
	// context. Vector order is independent of preemption order.
	peaks := map[int]int{}
	for _, irq := range m.Interrupts {
		h := measure(irq.Handler)
		floor := main.end
		for _, other := range m.Interrupts {
			if other.Priority < irq.Priority {
				floor = max(floor, other.FrameEnd)
				if irq.Bank != 0 && irq.Bank == other.Bank {
					return fmt.Errorf("overlapping interrupt banks")
				}
			} else if other.Priority == irq.Priority && other.Bank != irq.Bank {
				return fmt.Errorf("inconsistent bank for interrupt priority %d", irq.Priority)
			}
		}
		if irq.Priority != p.IRQPriorities[irq.Vector] || p.Interrupts[irq.Vector] != irq.Handler || m.FrameBase[irq.Handler] < floor ||
			irq.FrameBase != m.FrameBase[irq.Handler] || irq.FrameEnd != h.end {
			return fmt.Errorf("unsafe interrupt frame for %s", irq.Handler)
		}
		// Firmware vectors save the wrapper call's two stack bytes
		// for an optional helper at the deepest call site. Other
		// vectors use them for the wrapper's return address.
		if irq.Stack != 4+saveBudget(irq.Bank)+h.stack {
			return fmt.Errorf("incorrect interrupt stack for %s", irq.Handler)
		}
		peaks[irq.Priority] = max(peaks[irq.Priority], irq.Stack)
	}
	stack := main.stack + m.HelperStack
	for _, depth := range peaks {
		stack += depth
	}
	if s := m.Scheduler; s != nil && s.Resident {
		end := m.Placement.IndirectEnd
		for i := len(s.Slots) - 1; i > 0; i-- {
			slot := s.Slots[i]
			end -= slot.StackBytes
			if slot.StackBase != end || slot.StackBytes != stack-main.stack+switchBytes+slot.CallBytes || end < 128 {
				return fmt.Errorf("unsafe resident stack for %s", slot.Root)
			}
		}
	}
	if m.Stack != stack || !stackFits(m) {
		return fmt.Errorf("incorrect preemption stack bound")
	}
	return nil
}

func interruptSave(a *Asm) {
	for _, addr := range savedRegisters {
		a.emit(opPUSH, addr)
	}
}

// Resolve locations from the current sources, even on a linked cache hit.
func (out *Output) finishDiagnostics(p *ir.Program) {
	out.Warnings = p.Warnings
	if len(out.Map.Interrupts) == 0 {
		return
	}
	handlers := map[int]Interrupt{}
	for j := range out.Map.Interrupts {
		irq := &out.Map.Interrupts[j]
		for _, f := range p.Funcs {
			if f.Name == irq.Handler {
				irq.Location = fmt.Sprintf("%s:%d", f.File, f.DefinitionLine)
				break
			}
		}
		handlers[irq.Vector] = *irq
	}
	seen := map[int]bool{}
	for _, w := range p.CheckInterruptSetup(out.Map.Device()) {
		irq := handlers[w.Vector]
		if seen[w.Vector] {
			continue
		}
		seen[w.Vector] = true
		msg := fmt.Sprintf("%s: warning: interrupt vector %d (%s at %s) enabled with priority %d, declared %d (%s", w.At, w.Vector, irq.Handler, irq.Location, w.Level, irq.Priority, w.Register)
		if w.Write != "" {
			msg += " at " + w.Write
		}
		msg += ")"
		var banks, frames []string
		for _, other := range out.Map.Interrupts {
			level, enabled := w.Enabled[other.Vector]
			if !enabled || level == w.Level {
				continue
			}
			if other.Bank == irq.Bank && irq.Bank != 0 {
				banks = append(banks, other.Handler)
			}
			if max(irq.FrameBase, other.FrameBase) < min(irq.FrameEnd, other.FrameEnd) {
				frames = append(frames, other.Handler)
			}
		}
		if len(banks) > 0 {
			msg += fmt.Sprintf(", shared register bank %d with %s", irq.Bank, strings.Join(banks, ", "))
		}
		if len(frames) > 0 {
			msg += ", overlapping frames with " + strings.Join(frames, ", ")
		}
		out.Warnings = append(out.Warnings, msg)
	}
}
