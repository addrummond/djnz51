package mcs51

import (
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Changing slots or object order requires fresh placement so initializers,
// pointers and debug locations agree. A window alone can reuse the same
// scheduled instructions before bank selection and relocation.
type bankOptions struct {
	slots   map[string]int
	windows bool
	first   string
}

// Visit instructions in the bank selected by their interrupt owner.
// Unbanked handlers follow the same convention as foreground code.
func visitBankCode(a *Asm, owners map[string]int, visit func(int, int)) {
	bank, end := -1, ""
	for i, n := range a.nodes {
		if n.kind == labelNode {
			if b, ok := owners[n.label]; ok {
				bank, end = b, "@end."+n.label
			} else if n.label == end {
				bank = -1
			}
		} else if bank >= 0 {
			visit(i, bank)
		}
	}
}

func bankOwners(p *ir.Program, m Map) map[string]int {
	owners := functionBanks(p, m.Interrupts)
	for _, f := range p.Funcs {
		if _, ok := owners[f.Name]; !ok {
			owners[f.Name] = 0
		}
	}
	return owners
}

// Before relocation, both direct aliases and register operands use
// numbers 0..7. Count implicit operands too, including inline bindings.
// A register must be vacant in every handler sharing this priority.
func occupiedRegisters(n *node) byte {
	var mask byte
	for _, v := range n.args[:directArgs(*n)] {
		mask |= 1 << uint(v)
	}
	switch n.op {
	case opMOVAtR1D:
		mask |= 2
	case opMOVR0A, opXCHAtR0, opDJNZR0, opMOVAtR0A, opMOVAtR0D, opMOVAtR0I, opMOVAAtR0, opMOVDAtR0, opMOVXAtR0A:
		mask |= 1
	case opMOVR6A, opXCHR6:
		mask |= 1 << 6
	case opCJNER:
		mask |= 1 << uint(n.args[0])
	case opINLINE:
		mask |= byte(n.inline().touched[0] | n.inline().reads[0])
	}
	return mask
}

func bankBusy(owners map[string]int, variants ...*Asm) [4]byte {
	var busy [4]byte
	for _, a := range variants {
		if a == nil {
			continue
		}
		visitBankCode(a, owners, func(i, b int) {
			if b != 0 {
				busy[b] |= occupiedRegisters(&a.nodes[i])
			}
		})
	}
	return busy
}

func bankOperand(n node) int {
	switch n.op {
	case opMOVAD, opMOVDA, opMOVDI, opADD, opADDC, opSUBB, opANL, opORL, opXRL, opINC, opDEC, opDJNZ:
		if n.fixup() == nil {
			return n.args[0]
		}
	}
	return -1
}

func findBankUses(p *ir.Program, m Map, banks bankPlan, a, alt *Asm) bankOptions {
	var use bankOptions
	if banks.count() == 1 && !hasBankAggregate(m) {
		return use
	}
	owners := bankOwners(p, m)
	if banks.count() > 1 {
		busy := bankBusy(owners, a, alt)
		var scores [4][128]int
		visitBankCode(a, owners, func(i, b int) {
			if x := bankOperand(a.nodes[i]); b > 0 && x >= 8 && x < 128 {
				scores[b][x]++
			}
		})
		names := slices.Sorted(maps.Keys(m.Placement.Locations))
		for b := 1; b < banks.count(); b++ {
			for reg := range 8 {
				if busy[b]&(1<<reg) != 0 {
					continue
				}
				best, score := "", 0
				for _, name := range names {
					loc := m.Placement.Locations[name]
					if loc.Space != place.DATA || m.StorageBytes[name] != 1 || m.Overlays[name] != "" {
						continue
					}
					if _, used := use.slots[name]; !used && scores[b][loc.Address] > score {
						best, score = name, scores[b][loc.Address]
					}
				}
				if best == "" {
					break
				}
				if use.slots == nil {
					use.slots = map[string]int{}
				}
				use.slots[best] = 8*b + reg
			}
		}
	}
	if banks.count() <= 3 && peepholeAllowed(a) {
		use.windows, use.first = bankStoreOpportunities(a, owners, m, banks.count())
	}
	return use
}

// A label may be a source position with no incoming control flow.
// All other labels, fixups, calls and non-store instructions end a run.
func storeRun(nodes []node, start, base int) (end, count int) {
	end = start
	for j := start; j < len(nodes); j++ {
		n := nodes[j]
		if n.kind == labelNode && n.marker && n.ordinal == 0 {
			continue
		}
		if n.kind != instructionNode || n.fixup() != nil || n.trap() != "" || n.op != opMOVDI && n.op != opMOVDA || n.args[0] < base || n.args[0] >= base+8 {
			break
		}
		count++
		end = j + 1

	}
	return
}

// Rank actual runs of stores in the first eight bytes of each object.
// This includes aggregate fields and ignores arrays only used indirectly.
func bankStoreOpportunities(a *Asm, owners map[string]int, m Map, start int) (bool, string) {
	var roots [128]string
	var bases [128]int
	for name, loc := range m.Placement.Locations {
		if loc.Space != place.DATA || m.Overlays[name] != "" || m.StorageBytes[name] < 5 {
			continue
		}
		for x := loc.Address; x < loc.Address+min(8, m.StorageBytes[name]); x++ {
			roots[x], bases[x] = name, loc.Address
		}
	}
	scores := map[string]int{}
	best, aligned := "", false
	next := 0
	visitBankCode(a, owners, func(i, b int) {
		n := a.nodes[i]
		if b != 0 || i < next || n.op != opMOVDI && n.op != opMOVDA {
			return
		}
		x := n.args[0]
		if x >= 128 {
			return
		}
		if !aligned && x/8 >= start && x < 32 {
			if _, k := storeRun(a.nodes, i, x&^7); k > switchCost(x&^7) {
				aligned = true
			}
		}
		if name := roots[x]; name != "" && (bases[x]%8 != 0 || bases[x] >= 24 && start < 3) {
			if end, k := storeRun(a.nodes, i, bases[x]); k > switchCost(start*8) {
				scores[name] += k - switchCost(start*8)
				if scores[name] > scores[best] {
					best = name
				}
				next = end
			}
		}
	})
	return aligned, best
}

func applyBankUse(p *ir.Program, m Map, banks bankPlan, use *bankOptions, variants ...*Asm) bool {
	owners := bankOwners(p, m)
	busy := bankBusy(owners, variants...)
	var pinned [32]bool
	for _, addr := range use.slots {
		if busy[addr/8]&(1<<(addr%8)) != 0 {
			return false
		}
		pinned[addr] = true
	}
	changed := false
	for _, a := range variants {
		if a == nil {
			continue
		}
		var switches []bankRun
		canSwitch := use.windows && peepholeAllowed(a)
		next := 0
		visitBankCode(a, owners, func(i, b int) {
			n := &a.nodes[i]
			if b > 0 {
				if x := bankOperand(*n); x >= 8*b && x < 8*b+8 && pinned[x] {
					n.args = slices.Clone(n.args)
					n.args[0] = x % 8
					shortenRegister(n)
					changed = true
				}
				return
			}
			if !canSwitch || i < next || n.op != opMOVDI && n.op != opMOVDA {
				return
			}
			base := n.args[0] &^ 7
			if base < banks.count()*8 || base >= 32 {
				return
			}
			if end, count := storeRun(a.nodes, i, base); count > switchCost(base) {
				switches = append(switches, bankRun{i, end, base})
				next = end
			}
		})
		if len(switches) > 0 {
			insertBankRuns(a, switches)
			changed = true
		}
	}
	return changed
}

// Banks 1 and 2 need one bit operation each way. Toggling both
// select bits together with XRL preserves the other PSW bits.
func switchCost(base int) int {
	if base == 24 {
		return 6
	}
	return 4
}

type bankRun struct{ start, end, base int }

func insertBankRuns(a *Asm, runs []bankRun) {
	nodes := a.takeBuffer(len(a.nodes) + 2*len(runs))
	last := 0
	for _, r := range runs {
		nodes = append(nodes, a.nodes[last:r.start]...)
		bit := 0xd3
		if r.base == 16 {
			bit++
		}
		a.foregroundBanks |= r.base / 8
		enter, leave := node{op: opSETBIT, args: []int{bit}, localCode: true}, node{op: opCLRBIT, args: []int{bit}, localCode: true}
		if r.base == 24 {
			enter = node{op: opXRLDI, args: []int{0xd0, 0x18}, localCode: true}
			leave = enter
		}
		nodes = append(nodes, enter)
		for _, n := range a.nodes[r.start:r.end] {
			if n.kind == instructionNode {
				n.args = slices.Clone(n.args)
				n.args[0] -= r.base
				shortenRegister(&n)
				n.localCode = true
			}
			nodes = append(nodes, n)
		}
		nodes = append(nodes, leave)
		last = r.end
	}
	a.replaceNodes(append(nodes, a.nodes[last:]...))
}

// A small program can retain the initial image without ever choosing
// a register allocation trial. Keep its graph for the final comparison.
func hasBankAggregate(m Map) bool {
	for name, loc := range m.Placement.Locations {
		if loc.Space == place.DATA && m.StorageBytes[name] >= 5 {
			return true
		}
	}
	return false
}
