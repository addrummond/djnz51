package ir

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/target"
)

// PriorityMismatch describes one reachable configuration with delivery
// enabled. Bank assignments are only available after placement.
type PriorityMismatch struct {
	Vector, Level       int
	At, Register, Write string
	Enabled             map[int]int
}

type irqValue struct {
	knownBits
	write [8]string
}
type irqState map[string]irqValue

func (s *irqState) merge(other irqState) bool {
	if *s == nil {
		*s = maps.Clone(other)
		return true
	}
	changed := false
	for k, v := range *s {
		w := other[k]
		merged := irqValue{knownBits: v.meet(w.knownBits)}
		for b, at := range v.write {
			if at == w.write[b] {
				merged.write[b] = at
			}
		}
		if merged != v {
			(*s)[k] = merged
			changed = true
		}
	}
	return changed
}

type priorityAnalysis struct {
	*evaluator
	p       *Program
	regs    map[int]target.InterruptRegister
	levels  int
	vectors []int
	writes  map[string]bool
}

// CheckInterruptSetup starts at reset and follows direct calls from main.
// The analysis has its own state and never folds volatile accesses in IR.
func (p *Program) CheckInterruptSetup(dev target.Profile) []PriorityMismatch {
	if !p.FirmwareIRQs {
		return nil
	}
	a := priorityAnalysis{
		evaluator: newEvaluator(p), p: p, levels: dev.PriorityLevels(),
		regs: map[int]target.InterruptRegister{}, writes: map[string]bool{},
		vectors: slices.Sorted(maps.Keys(p.Interrupts)),
	}
	s := irqState{}
	for _, r := range dev.InterruptRegisters() {
		a.regs[r.Address] = r
		value := irqValue{knownBits: exactBits(Byte, 0)}
		for b := range value.write {
			value.write[b] = "reset"
		}
		s[r.Name] = value
	}
	// Skip call trees that cannot affect the interrupt controls.
	for _, j := range slices.Backward(p.callerOrder()) {
		f := &p.Funcs[j]
		for _, i := range f.Code {
			if i.Op == OpAsm || i.Op == OpCall && a.writes[i.Name] {
				a.writes[f.Name] = true
				break
			}
			if i.Op == OpStore {
				r := p.Registers[i.Name]
				addr := r.Address
				if r.Bit {
					addr &^= 7
				}
				if a.regs[addr].Name != "" || r.Type == Uint && a.regs[addr+1].Name != "" {
					a.writes[f.Name] = true
					break
				}
			}
		}
	}
	if !a.writes["main"] {
		return nil
	}
	_, warnings := a.call(a.funcs["main"], nil, s)
	return warnings
}

func (a *priorityAnalysis) check(s irqState, at string) []PriorityMismatch {
	if s["IE"].one&128 == 0 {
		return nil
	}
	enabled := map[int]int{}
	var warnings []PriorityMismatch
	for _, v := range a.vectors {
		en, lo, bit := target.InterruptBit(v)
		mask := uint64(1) << bit
		if bit >= 8 || s[en].one&mask == 0 {
			continue
		}
		level := 0
		reg := ""
		for b, name := range []string{lo, lo + "H"} {
			if 1<<b >= a.levels {
				break
			}
			x := s[name]
			if (x.zero|x.one)&mask == 0 {
				level = -1
				break
			}
			if x.one&mask != 0 {
				level |= 1 << b
			}
			if (level^a.p.IRQPriorities[v])&(1<<b) != 0 {
				reg = name
			}
		}
		if level < 0 {
			continue
		}
		enabled[v] = level
		if reg != "" {
			warnings = append(warnings, PriorityMismatch{v, level, at, reg, s[reg].write[bit], enabled})
		}
	}
	return warnings
}

// A page of unknown value makes a write conditional. Retain only bits
// that agree whether the write takes effect or goes to an alias.
func (a *priorityAnalysis) access(s irqState, r Register, store bool, x knownBits, at string) (knownBits, bool) {
	addr := r.Address
	if r.Bit {
		addr &^= 7
	}
	var result knownBits
	changed := false
	for j := 0; j < r.Type.Width(); j++ {
		reg, ok := a.regs[addr+j]
		if !ok {
			continue
		}
		page := s["SFRPAGE"]
		uncertain := len(reg.Pages) > 0 && !page.exact(Byte)
		if len(reg.Pages) > 0 && !uncertain && !slices.Contains(reg.Pages, byte(page.one)) {
			continue
		}
		old := s[reg.Name]
		shift := 8 * j
		if !store {
			if uncertain {
				continue
			}
			if r.Bit {
				b := r.Address & 7
				return knownBits{0xfe | (old.zero>>b)&1, (old.one >> b) & 1}, false
			}
			result.zero |= old.zero << shift
			result.one |= old.one << shift
			continue
		}
		val := knownBits{x.zero >> shift & 255, x.one >> shift & 255}
		if r.Bit {
			b := r.Address & 7
			mask := uint64(1) << b
			val = knownBits{old.zero&^mask | (x.zero&1)<<b, old.one&^mask | (x.one&1)<<b}
		}
		if uncertain {
			val = val.meet(old.knownBits)
		}
		if val != old.knownBits {
			changedBits := (old.one ^ val.one) | (old.zero ^ val.zero)
			for b := range old.write {
				if changedBits&(1<<b) != 0 {
					old.write[b] = at
				}
			}
			old.knownBits = val
			s[reg.Name] = old
			changed = changed || reg.Name != "SFRPAGE"
		}
	}
	return result, changed
}

// Revisit blocks when a join loses information. Replace diagnostics on
// each visit so transient facts from one predecessor cannot escape.
func (a *priorityAnalysis) call(f *Func, args []knownBits, input irqState) (irqState, []PriorityMismatch) {
	if f == nil || f.Recursion != nil || len(args) != len(f.Params) || a.steps <= 0 {
		return irqState{}, nil
	}
	private := map[string]bool{}
	for _, l := range f.Locals {
		if obj, ok := a.objects[l.Name]; ok && obj.base == l.Name && !l.Volatile && !a.exposed[l.Name] {
			private[l.Name] = true
		}
	}
	incoming := make([]irqState, len(f.Code))
	work := []int{0}
	incoming[0] = maps.Clone(input)
	leaders := make([]bool, len(f.Code))
	for _, i := range f.Code {
		if i.Op == OpJmp || i.Op == OpJz {
			leaders[i.Target] = true
		}
	}
	push := func(pc int, s irqState) {
		if pc < len(incoming) && incoming[pc].merge(s) {
			work = append(work, pc)
		}
	}
	values := make([]knownBits, len(f.Temps))
	reports := map[int][]PriorityMismatch{}
	var exit irqState
scan:
	for len(work) > 0 {
		start := work[0]
		work = work[1:]
		s := maps.Clone(incoming[start])
	block:
		for pc := start; pc < len(f.Code); pc++ {
			if pc != start && leaders[pc] {
				push(pc, s)
				break
			}
			a.steps--
			if a.steps < 0 {
				// Only the straight-line entry prefix is independent of back edges.
				for pos := 0; pos < len(f.Code); pos++ {
					if leaders[pos] || f.Code[pos].Op == OpJmp || f.Code[pos].Op == OpJz {
						for k := range reports {
							if k >= pos {
								delete(reports, k)
							}
						}
						break
					}
				}
				exit = irqState{}
				break scan
			}
			i := f.Code[pc]
			switch i.Op {
			case OpJmp:
				push(i.Target, s)
				break block
			case OpJz:
				x := values[i.X]
				if x.one == 0 {
					push(i.Target, s)
				}
				if !x.exact(f.Temps[i.X]) || x.one != 0 {
					push(pc+1, s)
				}
				break block
			case OpRet:
				for k := range private {
					delete(s, "@"+k)
				}
				exit.merge(s)
				break block
			case OpParam:
				values[i.Dst] = args[i.Value]
			case OpLoad:
				if r, ok := a.p.Registers[i.Name]; ok {
					values[i.Dst], _ = a.access(s, r, false, knownBits{}, "")
				} else {
					values[i.Dst] = s["@"+i.Name].knownBits
				}
			case OpStore:
				if r, ok := a.p.Registers[i.Name]; ok {
					at := fmt.Sprintf("%s:%d", cmp.Or(i.Origin, f.SourceFile(i.Line)), i.Line)
					delete(reports, pc)
					if _, changed := a.access(s, r, true, values[i.X], at); changed {
						reports[pc] = a.check(s, at)
					}
				} else if private[i.Name] {
					s["@"+i.Name] = irqValue{knownBits: values[i.X]}
				}
			case OpAsm:
				clear(s)
			case OpCall:
				if !a.writes[i.Name] {
					continue
				}
				params := make([]knownBits, len(i.Args))
				for j, t := range i.Args {
					params[j] = values[t]
				}
				s, reports[pc] = a.call(a.funcs[i.Name], params, s)
				if s == nil {
					break block
				}
			default:
				if i.definesTemp() {
					values[i.Dst] = a.integerBits(f, i, values)
				}
			}
		}
	}
	var warnings []PriorityMismatch
	for _, pc := range slices.Sorted(maps.Keys(reports)) {
		warnings = append(warnings, reports[pc]...)
	}
	return exit, warnings
}
