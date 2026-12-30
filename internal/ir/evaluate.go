package ir

// A pointer retains its object identity until placement. Its offset is never
// interpreted as a target address or allowed to escape into a literal.
type evalValue struct {
	origin *MetadataSource
	bits   uint64
	base   string
	known  bool
}

func number(n uint64) evalValue { return evalValue{bits: n, known: true} }

type evalObject struct {
	base         string
	offset, size int
}
type evalCell struct {
	base   string
	offset int
}
type evalByte struct {
	value        evalValue
	index, width int
}
type evalMemory map[evalCell]evalByte

func (m evalMemory) read(p evalValue, n int) evalValue {
	if !p.known || p.base == "" {
		return evalValue{}
	}
	var v uint64
	var pointer evalValue
	for k := 0; k < n; k++ {
		b, ok := m[evalCell{p.base, int(p.bits) + k}]
		if !ok {
			return evalValue{}
		}
		if b.value.base != "" {
			if b.width != n || b.index != k || (k > 0 && pointer != b.value) {
				return evalValue{}
			}
			pointer = b.value
			if k == n-1 {
				return b.value
			}
		} else {
			if pointer.known {
				return evalValue{}
			}
			v |= (b.value.bits >> (8 * b.index) & 255) << (8 * k)
		}
	}
	return number(v)
}

func (m evalMemory) write(p evalValue, n int, v evalValue) {
	for k := 0; k < n; k++ {
		key := evalCell{p.base, int(p.bits) + k}
		if v.known {
			m[key] = evalByte{v, k, n}
		} else {
			delete(m, key)
		}
	}
}

type evalFailure struct {
	line                      int
	callee, reason, assertion string
}

// Track automatic storage and immutable CODE bytes. Mutable globals
// stay unknown even when their initializer values are available.
type evaluator struct {
	returns     map[string]knownBits
	pending     []MetadataFact
	caller      MetadataSource
	pointerType Type
	failed      map[string][]evalFailure
	result      *Program
	sizes       map[string]int
	exposed     map[string]bool
	funcs       map[string]*Func
	tables      map[string][]byte
	objects     map[string]evalObject
	owners      map[string]string
	steps       int
	reason      string
	assertion   string // Diagnostic for the assertion reached on the current evaluation path.
	memo        map[evalKey]evalValue
}
type evalKey struct {
	name string
	args [MaxParams]uint64
}

func newEvaluator(p *Program) *evaluator {
	e := &evaluator{
		pointerType: p.pointerType(),
		funcs:       map[string]*Func{}, tables: map[string][]byte{},
		objects: map[string]evalObject{}, owners: map[string]string{},
		steps: 200000, memo: map[evalKey]evalValue{},
		failed: map[string][]evalFailure{},
	}
	e.sizes = map[string]int{}
	e.exposed = map[string]bool{}
	for _, t := range p.Tables {
		if _, fixed := p.FixedCode[t.Name]; !fixed {
			e.tables[t.Name] = t.Data
		}
	}
	// Address bytes are unknown until final placement.
	for _, r := range p.Addresses {
		delete(e.tables, r.Destination)
	}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		e.funcs[f.Name] = f
		for _, v := range f.Locals {
			if !v.Volatile {
				e.objects[v.Name] = evalObject{v.Name, 0, v.Type.Width()}
				e.owners[v.Name] = f.Name
			}
		}
		for _, o := range f.Objects {
			valid := !o.Union
			for _, name := range o.Members {
				if _, ok := e.objects[name]; !ok {
					valid = false
				}
			}
			off := 0
			for _, name := range o.Members {
				if !valid {
					delete(e.objects, name)
					continue
				}
				width := e.objects[name].size
				e.objects[name] = evalObject{o.Name, off, o.Size}
				off += width
				e.owners[o.Name] = f.Name
			}
		}
	}
	for _, o := range e.objects {
		e.sizes[o.base] = o.size
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == OpAddr {
				e.exposed[e.objects[i.Name].base] = true
			}
			if i.Op == OpCall {
				for _, base := range i.Bases {
					e.exposed[e.objects[base].base] = true
				}
			}
		}
	}
	return e
}

func (e *evaluator) address(i Inst, x, y evalValue, n int) evalValue {
	var p evalValue
	switch i.Op {
	case OpIndLoad:
		p = x
	case OpIndStore:
		p = y
	default:
		if data, ok := e.tables[i.Name]; ok && i.Op == OpAddr && x.known && x.base == "" && x.bits <= uint64(len(data)) {
			return evalValue{bits: x.bits, base: i.Name, known: true}
		}
		o, ok := e.objects[i.Name]
		if !ok {
			return evalValue{}
		}
		off := number(0)
		switch i.Op {
		case OpAddr, OpALoad:
			off = x
		case OpAStore:
			off = y
		}
		if !off.known || off.base != "" || off.bits > uint64(o.size-o.offset) {
			return evalValue{}
		}
		p = evalValue{bits: uint64(o.offset) + off.bits, base: o.base, known: true}
	}
	if !p.known || p.base == "" || p.bits+uint64(n) > uint64(e.sizes[p.base]) {
		return evalValue{}
	}
	return p
}

func (e *evaluator) expression(f *Func, i Inst, x, y evalValue, m evalMemory) evalValue {
	t := f.Temps[i.Dst]
	switch i.Op {
	case OpAddr:
		return e.address(i, x, y, 0)
	case OpALoad, OpIndLoad, OpLoad:
		if i.Volatile {
			return evalValue{}
		}
		// Keep table addresses out of writable evalMemory. The table
		// set excludes fixed locations and unresolved relocations.
		if i.Op == OpIndLoad && x.known {
			if data, ok := e.tables[x.base]; ok && x.bits <= uint64(len(data)) && int(x.bits)+t.Width() <= len(data) {
				return e.tableNumber(x.base, data, int(x.bits), t.Width())
			}
		}
		return m.read(e.address(i, x, y, t.Width()), t.Width())
	case OpLookup:
		data := e.tables[i.Name]
		if !i.Volatile && x.known && x.base == "" && x.bits <= uint64(len(data)) && int(x.bits)+t.Width() <= len(data) {
			return e.tableNumber(i.Name, data, int(x.bits), t.Width())
		}
		return evalValue{}
	case OpConst:
		return number(i.Value)
	case OpConv:
		if !x.known || x.base != "" {
			return evalValue{}
		}
	case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe:
		if !x.known || !y.known {
			return evalValue{}
		}
		if x.base != "" || y.base != "" {
			if x.base != "" && y.base == "" && t == e.pointerType && (i.Op == OpAdd || i.Op == OpSub) {
				delta := y.bits
				if i.Op == OpSub {
					delta = -delta
				}
				x.bits = (x.bits + delta) & t.mask()
				if x.bits <= maxObjectSize {
					return x
				}
			}
			return evalValue{}
		}
	default:
		return evalValue{}
	}
	a := signedValue(x.bits, f.Temps[i.X])
	var b int64
	if i.Op != OpConv {
		b = signedValue(y.bits, f.Temps[i.Y])
	}
	v, msg := constantValue(i, f.Temps, a, b, false)
	if msg != "" {
		e.reason = msg
		return evalValue{}
	}
	return number(uint64(v) & (1<<(8*t.Width()) - 1))
}

func (e *evaluator) call(i Inst, vals []evalValue, mem evalMemory, depth int) (evalValue, bool) {
	f := e.funcs[i.Name]
	if f == nil || depth > 24 || f.Recursion != nil || len(f.Temps) > 8192 {
		e.reason = "call depth or frame limit"
		return evalValue{}, false
	}
	args := make([]evalValue, len(i.Args))
	key := evalKey{name: i.Name}
	pure := true
	for k, id := range i.Args {
		a := vals[id]
		if !a.known {
			e.reason = "runtime argument to " + i.Name
			return evalValue{}, false
		}
		args[k] = a
		key.args[k] = a.bits
		if a.base != "" || i.baseAt(k) != "" {
			pure = false
		}
	}
	// A specialized pointer may be represented only by a base in Arguments.
	for _, a := range f.Arguments {
		if a.Base != "" {
			pure = false
		}
	}
	if pure {
		if v, ok := e.memo[key]; ok {
			return v, true
		}
	}
	// Charge for frame allocation as well as executed instructions.
	e.steps -= len(f.Temps) / 8
	path := evalPath{evaluator: e, f: f, mode: concreteCall, args: args, mem: mem, depth: depth, pure: pure}
	start := len(e.pending)
	x, ok := path.run()
	if !ok || !x.known || x.base != "" {
		e.pending = e.pending[:start]
		return evalValue{}, false
	}
	for k := range mem {
		if e.owners[k.base] == f.Name {
			delete(mem, k)
		}
	}
	if path.pure && start == len(e.pending) && len(e.memo) < 4096 {
		e.memo[key] = x
	}
	return x, true
}
