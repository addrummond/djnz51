package mcs51

import (
	_ "embed"
	"fmt"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
)

//go:embed runtime/threads.c
var runtimeC []byte

func (o Options) threadDefines() []string {
	return []string{fmt.Sprintf("__DJNZ51_THREADS=%d", o.Threads)}
}

func (o Options) threadRuntime() (ir.Unit, error) {
	if o.Threads < 2 || o.Threads > 16 || len(o.Interrupts) != 0 {
		return ir.Unit{}, fmt.Errorf("threads require -max-threads 2..16 and firmware interrupts")
	}
	var sources *cpp.Sources
	if o.Listing != nil {
		sources = o.Listing.Sources
	}
	data, err := cpp.ProcessSource("<scheduler>", runtimeC, o.threadDefines(), sources)
	return ir.Unit{Name: "<scheduler>", Source: data}, err
}

// Scheduler describes the fixed reservations and the interrupt that
// owns preemption. Remaining and Busy are direct DATA addresses.
type Scheduler struct {
	Resident                                      bool `json:",omitempty"`
	Exchange                                      bool `json:",omitempty"` // Two slots share one suspended image.
	SharedBytes                                   int  `json:",omitempty"` // Direct frame bytes immediately below Remaining.
	TickHandler                                   string
	Quantum, TickHz, Remaining, Busy, SwitchBytes int
	Slots                                         []ThreadSlot
}

// ThreadSlot saves shared frames followed by either SP or a length and stack image.
type ThreadSlot struct {
	StackBase, StackBytes          int `json:",omitempty"`
	Root                           string
	Path                           []string
	XDATA, Bytes                   int
	FrameBase, FrameEnd, CallBytes int
}

// Keep the ordinary main stack. Append worker stacks only when the
// unused IDATA tail covers every worker, including nested interrupts.
func (s *Scheduler) placeResident(start, stack int) int {
	deepest := 0
	for _, slot := range s.Slots {
		deepest = max(deepest, slot.CallBytes)
	}
	overhead := stack - deepest
	end := start
	for _, slot := range s.Slots[1:] {
		end += overhead + slot.CallBytes
	}
	if end > 256 {
		return start
	}
	s.Resident = true
	for i := range s.Slots {
		slot := &s.Slots[i]
		slot.Bytes = s.SharedBytes + 1
		if i != 0 {
			slot.StackBase, slot.StackBytes = start, overhead+slot.CallBytes
			start += slot.StackBytes
		}
	}
	return end
}

// A voluntary call can be interrupted before its first instruction.
// Reserve both PCs, the complete register set, and the page byte.
const switchBytes = 2 + 2 + len(savedRegisters) + 1

func (s *Scheduler) add(root string, path []string, depth, base, end int) {
	s.Slots = append(s.Slots, ThreadSlot{Root: root, Path: path, Bytes: 1 + depth + switchBytes, FrameBase: base, FrameEnd: end, CallBytes: depth})
}

// The dispatcher is shared by the tick interrupt and voluntary yields.
// Only a function-level hint can spend flash on this shared code.
func hotTickIndex(p *ir.Program) int {
	for j := range p.Funcs {
		if f := &p.Funcs[j]; f.Name == p.TickHandler && f.Hot >= 2 {
			return j
		}
	}
	return -1
}

// A tick enters with the hardware PC and the firmware wrapper's full
// save. A voluntary LCALL supplies the same PC pair. RETI consumes only
// the trampoline address, restoring hardware paging before we read it.
func emitScheduler(a *Asm, m Map, p *ir.Program) {
	s := m.Scheduler
	unroll := hotTickIndex(p) >= 0
	const ea = 0xaf
	const sp = 0x81
	base := max(m.RAM, m.StackBase)
	state, current := m.Data["__state"], m.Data["__current"]
	page := 0xe0 // padding on unpaged devices
	if paged(m) {
		page = 0xa7
	}
	a.Line(0)
	a.Label("@tick.return")
	returnLabel := "@irq.return"
	if paged(m) {
		a.emit(opPOP, page)
		returnLabel = "@irq.restored"
	}
	a.emit(opMOVAD, m.Data["__tick_request"])
	a.jump(opJZ, returnLabel)
	a.emit(opMOVDI, m.Data["__tick_request"], 0)
	a.jump(opDJNZ, returnLabel, s.Remaining)
	a.emit(opMOVAD, s.Busy)
	a.jump(opJZ, "@tick.ready")
	// A tick delivered mid-copy counts toward the incoming slice.
	// Defer another switch to the next tick after dispatch.
	a.emit(opMOVDI, s.Remaining, 1)
	a.jump(opJMP, returnLabel)
	a.Label("@tick.ready")
	a.jump(opJBC, "@tick.masked", ea)
	a.jump(opJMP, "@thread.trap")
	a.Label("@tick.masked")
	a.jump(opLCALL, "@release.irq")
	a.jump(opJMP, "@dispatch")
	a.Label("@release.irq")
	a.emit(opRETI)

	a.Label("@__switch_request")
	a.jump(opJBC, "@yield.masked", ea)
	a.Label("@thread.trap")
	a.jump(opJMP, "@thread.trap")
	a.Label("@yield.masked")
	a.Label("@__exit_request")
	for _, irq := range m.Interrupts {
		if irq.Handler == s.TickHandler && irq.Vector < 6 {
			a.jump(opJNB, "@thread.trap", 0xa8+irq.Vector)
		}
	}
	interruptSave(a)
	a.Label("@dispatch")
	a.emit(opPUSH, page)
	a.emit(opMOVDI, s.Remaining, s.Quantum)
	a.emit(opMOVDI, s.Busy, 1)
	// SP covers the entire outgoing image. Each nested interrupt
	// saves the scheduler registers strictly above it.
	a.emit(opSETBIT, ea)
	a.emit(opMOVRD, 2, current)
	a.Label("@next")
	a.emit(opINCR, 2)
	a.emit(opMOVAR, 2)
	a.jump(opCJNEA, "@index", len(s.Slots))
	a.emit(opCLR_A)
	a.emit(opMOVRA, 2)
	a.Label("@index")
	a.emit(opADDI, state)
	a.emit(opMOVR0A)
	a.emit(opMOVAAtR0)
	a.emit(opDECA)
	a.jump(opJZ, "@fresh")
	a.emit(opDECA)
	a.jump(opJNZ, "@next")
	a.emit(opMOVRI, 3, 0)
	a.jump(opJMP, "@chosen")
	a.Label("@fresh")
	a.emit(opMOVAtR0I, 2)
	a.emit(opMOVRI, 3, 1)
	a.Label("@chosen")
	a.emit(opMOVAR, 2)
	a.emit(opXRL, current)
	a.jump(opJZ, "@resume")

	// R0 walks IDATA, R1 counts live bytes, R2 and R3 hold the
	// destination and its initial state. None live on the stack.
	selectImage := func(prefix string) {
		for j, slot := range s.Slots {
			next := fmt.Sprintf("%s.%d", prefix, j)
			if j+1 < len(s.Slots) {
				a.jump(opCJNEA, next, j)
			}
			a.emit(opMOVDPTR, slot.XDATA)
			a.jump(opJMP, prefix)
			a.Label(next)
		}
		a.Label(prefix)
	}
	// A fixed prefix holds the private state of shared functions. Place
	// it before the length byte so the stack copy stays variable length.
	transfer := func(save bool) {
		if s.Exchange {
			a.emit(opMOVXAAtDPTR)
			a.emit(opXCHAtR0)
			a.emit(opMOVXAtDPTRA)
		} else if save {
			a.emit(opMOVAAtR0)
			a.emit(opMOVXAtDPTRA)
		} else {
			a.emit(opMOVXAAtDPTR)
			a.emit(opMOVAtR0A)
		}
		a.emit(opINCR, 0)
	}
	copyFrame := func(label string, save bool) {
		if s.SharedBytes == 0 {
			return
		}
		a.emit(opMOVRI, 0, s.Remaining-s.SharedBytes)
		group := 1
		// A loop costs four bytes for the count and DJNZ. A second
		// straight-line transfer costs four bytes, or five for exchange.
		if unroll || s.SharedBytes == 2 && !s.Exchange {
			group = min(4, s.SharedBytes)
		}
		count := (s.SharedBytes + group - 1) / group
		if count > 1 {
			a.emit(opMOVRI, 1, count)
			if count*group != s.SharedBytes {
				a.jump(opJMP, label+".tail")
			}
			a.Label(label)
		}
		for j := range group {
			if j > 0 && j == count*group-s.SharedBytes {
				a.Label(label + ".tail")
			}
			transfer(save)
			a.emit(opINCDPTR)
		}
		if count > 1 {
			a.jump(opDJNZ, label, 1)
		}
	}
	// A live stack includes the entire register save and PC. The stack
	// reservation above the image leaves room for n+1 in a byte. ADD
	// clears carry, so RRC gives ceil(n/2) and C=0 for odd lengths.
	copyStack := func(label string, save bool) {
		a.emit(opMOVRI, 0, base)
		if unroll {
			if !save {
				a.emit(opMOVAR, 1)
			}
			a.emit(opADDI, 1)
			a.emit(opRRC)
			a.emit(opMOVRA, 1)
			a.jump(opJNC, label+".last")
		}
		a.Label(label)
		if unroll {
			a.emit(opINCDPTR)
			transfer(save)
			a.Label(label + ".last")
		}
		a.emit(opINCDPTR)
		transfer(save)
		a.jump(opDJNZ, label, 1)
	}
	if s.Resident {
		// Interrupts use the outgoing stack until the single write to SP.
		// A fresh slot ignores the saved SP, including on slot reuse.
		if s.Exchange {
			a.emit(opMOVDPTR, s.Slots[0].XDATA)
			copyFrame("@exchange", true)
			a.emit(opMOVXAAtDPTR)
			a.emit(opMOVRA, 4)
		} else {
			a.emit(opMOVAD, current)
			selectImage("@save")
			copyFrame("@save.frame", true)
		}
		a.emit(opMOVAD, sp)
		a.emit(opMOVXAtDPTRA)
		a.emit(opMOVDR, current, 2)
		a.emit(opMOVAR, 3)
		a.jump(opJNZ, "@start.thread")
		if s.Exchange {
			a.emit(opMOVDR, sp, 4)
		} else {
			a.emit(opMOVAR, 2)
			selectImage("@load")
			copyFrame("@load.frame", false)
			a.emit(opMOVXAAtDPTR)
			a.emit(opMOVDA, sp)
		}
	} else if s.Exchange {
		// Exactly one suspended image. Exchange its fixed frame and
		// the larger of the two live stacks in place. The length byte
		// excludes padding, so only live bytes are ever consumed.
		a.emit(opMOVDPTR, s.Slots[0].XDATA)
		copyFrame("@exchange", true)
		a.emit(opMOVAR, 3)
		a.jump(opJNZ, "@exchange.fresh")
		a.emit(opMOVXAAtDPTR)
		a.Label("@exchange.fresh")
		// A fresh slot has no saved length. R3 is 1 in that case,
		// smaller than any outgoing stack and ignored after exchange.
		a.emit(opMOVRA, 4)
		a.emit(opMOVAD, sp)
		a.emit(opADDI, (257-base)&255)
		a.emit(opMOVXAtDPTRA)
		a.emit(opMOVRA, 1)
		a.emit(opCLR)
		a.emit(opSUBBR, 4)
		a.jump(opJNC, "@exchange.stack")
		// Raise SP before touching the incoming tail. Nested interrupts
		// must run strictly above both stacks throughout the exchange.
		a.emit(opMOVAR, 4)
		a.emit(opMOVRA, 1)
		a.emit(opADDI, base-1)
		a.emit(opMOVDA, sp)
		a.Label("@exchange.stack")
		copyStack("@exchange.byte", false)
		a.emit(opMOVDR, current, 2)
		a.emit(opMOVAR, 3)
		a.jump(opJNZ, "@start.thread")
		a.emit(opMOVAR, 4)
		a.emit(opADDI, base-1)
		a.emit(opMOVDA, sp)
	} else {
		a.emit(opMOVAD, current)
		selectImage("@save")
		copyFrame("@save.frame", true)
		a.emit(opMOVAD, sp)
		a.emit(opADDI, (257-base)&255)
		if !unroll {
			a.emit(opMOVRA, 1)
		}
		a.emit(opMOVXAtDPTRA)
		copyStack("@save.byte", true)
		a.emit(opMOVDR, current, 2)
		a.emit(opMOVAR, 3)
		a.jump(opJNZ, "@start.thread")
		a.emit(opMOVAR, 2)
		selectImage("@load")
		copyFrame("@load.frame", false)
		a.emit(opMOVXAAtDPTR)
		a.emit(opMOVRA, 1)
		a.emit(opADDI, base-1)
		a.emit(opMOVDA, sp)
		copyStack("@load.byte", false)
	}
	a.Label("@resume")
	a.emit(opCLRBIT, ea)
	a.emit(opMOVDI, s.Busy, 0)
	a.emit(opPOP, page)
	for j := len(savedRegisters) - 1; j >= 0; j-- {
		a.emit(opPOP, savedRegisters[j])
	}
	a.emit(opSETBIT, ea)
	a.emit(opRET)
	a.Label("@start.thread")
	a.emit(opCLRBIT, ea)
	a.emit(opMOVDI, s.Busy, 0)
	if !s.Resident {
		a.emit(opMOVDI, sp, base-1)
	}
	if paged(m) {
		a.emit(opMOVDI, page, 0)
	}
	a.emit(opMOVDI, 0xd0, 0)
	a.emit(opMOVAR, 2)
	for j, slot := range s.Slots[1:] {
		next := fmt.Sprintf("@start.next.%d", j)
		a.jump(opCJNEA, next, j+1)
		if s.Resident {
			a.emit(opMOVDI, sp, slot.StackBase-1)
		}
		a.emit(opSETBIT, ea)
		initial, addresses := p.ThreadInitial(slot.Root)
		initializeValues(a, m.Placement, initial, true)
		initializeAddresses(a, m, addresses)
		a.jump(opLJMP, slot.Root)
		a.Label(next)
	}
	a.jump(opJMP, "@thread.trap")
}

func paged(m Map) bool { return m.Device().PagedFamily() != nil || m.Device().EFM8SB1() }
