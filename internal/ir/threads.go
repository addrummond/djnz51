package ir

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// The assembly dispatcher needs an immediate reload. The C sleep
// implementation reads the same tick frequency reported in the map.
func (m *checkedModule) threadTiming(p *Program, values map[string]uint64) error {
	hz := values["djnz51_tick_hz"]
	if hz < 1 || hz > 32767 {
		return fmt.Errorf("define const unsigned djnz51_tick_hz in one source file (1..32767)")
	}
	q := uint64(1)
	if d := m.linked["djnz51_quantum"]; d.defined || d.tentative {
		q = values["djnz51_quantum"]
		if q < 1 || q > 255 {
			return fmt.Errorf("define const unsigned djnz51_quantum in one source file (1..255)")
		}
	}
	p.TickHz, p.Quantum = int(hz), int(q)
	return nil
}

func (p *Program) checkThreads(owners map[string]string) error {
	handlers := map[string]int{}
	for v, h := range p.Interrupts {
		handlers[h] = v
	}
	for _, f := range p.Funcs {
		root := owners[f.Name]
		v, isr := handlers[root]
		for pc, i := range f.Code {
			if isr && i.Op == OpCall {
				name, _, _ := strings.Cut(i.Name, ".")
				switch name {
				case "thrd_create", "thrd_detach":
					return fmt.Errorf("interrupt %s cannot change thread slots", root)
				}
			}
			if i.Op != OpStore {
				continue
			}
			switch i.Name {
			case "__tick_request":
				if !isr || root != f.Name || p.IRQPriorities[v] != 0 || p.TickHandler != "" {
					return fmt.Errorf("djnz51_scheduler_tick requires one direct call in a lowest-priority interrupt handler")
				}
				for k, branch := range f.Code {
					if (branch.Op == OpJmp || branch.Op == OpJz) && branch.Target <= pc && pc <= k {
						return fmt.Errorf("djnz51_scheduler_tick cannot appear in a loop")
					}
				}
				p.TickHandler = f.Name
			case "__switch_request", "__exit_request":
				if isr {
					return fmt.Errorf("interrupt %s cannot yield or block", root)
				}
			}
		}
	}
	if p.TickHandler == "" {
		return fmt.Errorf("missing djnz51_scheduler_tick in firmware interrupt handler")
	}
	return p.checkThreadMasks()
}

func (p *frontend) threadLocal(d declaration) {
	if d.function || d.table || d.target != "" {
		p.fail(d.pos, "thread-local storage requires a RAM object")
		return
	}
	if p.module.tls == nil {
		p.module.tls = map[string]bool{}
	}
	p.module.tls[d.name] = true
}

// Clone complete storage groups, including separately named record fields.
// Main uses the original objects initialized by startup.
func (p *Program) prepareTLS(names map[string]bool) error {
	if len(names) == 0 {
		return nil
	}
	objects, globals := p.Objects, p.Globals
	for _, obj := range objects {
		if names[obj.Name] {
			for _, field := range obj.Members {
				names[field] = true
			}
		}
	}
	for _, a := range p.Addresses {
		if names[a.Base] {
			return fmt.Errorf("thread-local address in static initializer")
		}
	}
	p.tls = map[string]map[string]string{}
	for _, root := range p.ThreadRoots {
		rename := map[string]string{}
		p.tls[root] = rename
		for name := range names {
			dst := root + "." + name
			rename[name] = dst
			if p.Bools[name] {
				p.Bools[dst] = true
			}
			if region := p.RAMRegions[name]; region != "" {
				p.RAMRegions[dst] = region
			}
		}
		for _, g := range globals {
			if dst := rename[g.Name]; dst != "" {
				g.Name = dst
				p.Globals = append(p.Globals, g)
			}
		}
		for _, o := range objects {
			if dst := rename[o.Name]; dst != "" {
				o.Name = dst
				o.Members = slices.Clone(o.Members)
				for j, m := range o.Members {
					o.Members[j] = rename[m]
				}
				p.Objects = append(p.Objects, o)
			}
		}
	}
	return nil
}

// ThreadInitial includes implicit zero bytes because a fresh dispatch
// may reuse storage dirtied by a terminated thread.
func (p *Program) ThreadInitial(root string) (map[string][]byte, []AddressInit) {
	rename := p.tls[root]
	if len(rename) == 0 {
		return nil, nil
	}
	initial := map[string][]byte{}
	add := func(name string, size int) {
		if dst := rename[name]; dst != "" {
			b := make([]byte, size)
			copy(b, p.Initial[name])
			initial[dst] = b
		}
	}
	for _, g := range p.Globals {
		add(g.Name, g.Type.Width())
	}
	for _, o := range p.Objects {
		if rename[o.Name] != "" {
			for _, field := range o.Members {
				delete(initial, rename[field])
			}
			add(o.Name, o.Size)
		}
	}
	var addresses []AddressInit
	for _, a := range p.Addresses {
		if dst := rename[a.Destination]; dst != "" {
			a.Destination = dst
			addresses = append(addresses, a)
		}
	}
	return initial, addresses
}

// Select the firmware clock before reachability so only one sleep
// implementation and its private state occupy the linked image.
func (p *Program) useCalendarSleep() {
	for _, f := range p.Funcs {
		if f.Name != "thrd_sleep" {
			continue
		}
		for k, i := range f.Code {
			if i.Op == OpCall && i.Name == "__sleep_ticks" {
				f.Code[k].Name = "__sleep_utc"
			}
		}
	}
}

// Callback reachability determines whether any slot can receive a
// function, register a destructor or sleep. Remove impossible calls
// before building dispatchers and specializing the slot roots.
func (p *Program) trimThreadRuntime(live map[string]bool) {
	for j := range p.Funcs {
		f := &p.Funcs[j]
		if f.Name == "__thread_destruct" && !live["tss_create"] || f.Name == "__thread_run" && !live["thrd_create"] {
			f.Code = []Inst{{Op: OpRet, X: -1}}
			f.Locals, f.Temps, f.Objects = nil, nil, nil
		}
		for k, i := range f.Code {
			if i.Op == OpCall && (i.Name == "__advance_tick" && !live["__sleep_ticks"] || i.Name == "__thread_destruct" && !live["tss_create"]) {
				f.Code[k] = Inst{Op: OpJmp, Target: k + 1, Line: i.Line}
			}
		}
	}
}

// Only the generated thread unit's private arrays and the standard
// library generator state are eligible. The assembly dispatcher owns
// the external state and current slot even without a worker.
func (p *Program) trimRuntimeStorage(prefix string) {
	if len(p.ThreadRoots) != 0 {
		// Only join reads the saved result or registers a waiter. Only
		// detach can set the detached flag. The arrays are private to the
		// generated unit and initialized to zero on startup.
		unused := map[string]bool{prefix + "result": true, prefix + "joiner": true, prefix + "detached": true}
		for _, f := range p.Funcs {
			switch f.Name {
			case "thrd_join":
				delete(unused, prefix+"result")
				delete(unused, prefix+"joiner")
			case "thrd_detach":
				delete(unused, prefix+"detached")
			}
		}
		for j := range p.Funcs {
			f := &p.Funcs[j]
			if f.Name != "thrd_exit" && f.Name != "thrd_create" && f.Name != "thrd_join" && f.Name != "thrd_detach" {
				continue
			}
			for pc, i := range f.Code {
				if i.Op == OpALoad && unused[i.Name] {
					f.Code[pc] = Inst{Op: OpConst, Dst: i.Dst, Line: i.Line, Origin: i.Origin}
				}
			}
			f.filterCode(f.Code, func(_ int, i Inst) bool { return i.Op != OpAStore || !unused[i.Name] })
		}
	}
	used := map[string]bool{}
	for _, a := range p.Addresses {
		used[a.Base] = true
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			used[i.Name] = true
			for _, name := range i.Bases {
				used[name] = true
			}
		}
	}
	drop := func(name string) bool {
		runtime := name == "__djnz_rand_state" || len(p.ThreadRoots) > 0 && strings.HasPrefix(name, prefix)
		return runtime && !used[name]
	}
	p.Globals = slices.DeleteFunc(p.Globals, func(g Global) bool { return drop(g.Name) })
	p.Objects = slices.DeleteFunc(p.Objects, func(o Object) bool { return drop(o.Name) })
}

// Track literal IE and bit writes within straight-line code. Unknown
// callers, assembly and joins leave checking to the dispatch guard.
func (p *Program) checkThreadMasks() error {
	mask := 128
	for v, h := range p.Interrupts {
		if h == p.TickHandler && v < 6 {
			mask |= 1 << v
		}
	}
	for _, f := range p.Funcs {
		labels := map[int]bool{}
		for _, i := range f.Code {
			if i.Op == OpJmp || i.Op == OpJz {
				labels[i.Target] = true
			}
		}
		constants := map[int]int{}
		disabled := 0
		for pc, i := range f.Code {
			if labels[pc] {
				disabled = 0
			}
			switch i.Op {
			case OpConst:
				constants[i.Dst] = int(i.Value)
			case OpConv:
				if v, ok := constants[i.X]; ok {
					constants[i.Dst] = v
				}
			case OpStore:
				r, ok := p.Registers[i.Name]
				if !ok {
					continue
				}
				bits := 0
				if r.Bit && r.Address >= 0xa8 && r.Address <= 0xaf {
					bits = mask & (1 << (r.Address - 0xa8))
				} else if !r.Bit && r.Address == 0xa8 {
					bits = mask
				}
				disabled &^= bits
				if v, ok := constants[i.X]; ok {
					if !r.Bit {
						disabled |= bits &^ v
					} else if v == 0 {
						disabled |= bits
					}
				}
			case OpCall:
				name, _, _ := strings.Cut(i.Name, ".")
				switch name {
				case "thrd_yield", "thrd_join", "thrd_exit", "thrd_sleep", "mtx_lock", "mtx_timedlock", "cnd_wait", "cnd_timedwait", "call_once":
					if disabled != 0 {
						return fmt.Errorf("%s:%d: %s requires enabled interrupts and scheduler tick", f.Name, i.Line, name)
					}
				}
				disabled = 0
			case OpAsm, OpJmp, OpJz:
				disabled = 0
			}
		}
	}
	return nil
}

// SlotFold identifies a scheduler lookup replaced in one thread's copy.
type SlotFold struct {
	Ref, Slot int
	Function  string
}

// Each thread root has a fixed slot before frame sharing. Interrupts
// can run in any slot and must still read the current slot at runtime.
func (p *Program) specializeSlots() (map[string]bool, bool, error) {
	owners, err := p.entryOwners(nil, false)
	if err != nil {
		return nil, false, err
	}
	slots := map[string]int{"main": 0}
	for k, root := range p.ThreadRoots {
		slots[root] = k + 1
	}
	clones := map[string]bool{}
	current := map[string]bool{}
	for _, f := range p.Funcs {
		base, _, clone := strings.Cut(f.Name, ".irq")
		if clone {
			clones[base] = true
			clones[f.Name] = true
		}
		if base == "thrd_current" && filepath.Base(f.File) == "<scheduler>" {
			current[f.Name] = true
		}
	}
	changed := false
	for j := range p.Funcs {
		f := &p.Funcs[j]
		slot, ok := slots[owners[f.Name]]
		if !ok {
			continue
		}
		copied := false
		for pc, i := range f.Code {
			if i.Op != OpCall || !current[i.Name] || i.Dst < 0 {
				continue
			}
			if !copied {
				f.Code = slices.Clone(f.Code)
				copied = true
			}
			if p.Listing && i.Line > 0 {
				p.SlotFolds = append(p.SlotFolds, SlotFold{i.Line, slot, f.Name})
			}
			f.Code[pc] = Inst{Op: OpConst, Dst: i.Dst, Value: uint64(slot), Line: i.Line, Origin: i.Origin}
			changed = true
		}
	}
	return clones, changed, nil
}
