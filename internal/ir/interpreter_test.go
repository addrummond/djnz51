package ir

import (
	"errors"
	"fmt"
	"slices"
)

type access struct {
	name  string
	write bool
	value uint64
}

// machine executes the IR directly. Only volatile accesses are visible to
// the host. A hook can supply a fresh input immediately before each load.
type machine struct {
	far      bool
	records  map[string]recordView
	pages    []string
	funcs    map[string]Func
	tables   map[string][]byte
	arrays   map[string][]byte
	volatile map[string]bool
	mem      map[string]uint64
	widths   map[string]int
	trace    []access
	read     func(string) (uint64, error)
	budget   int
}

// A record and all of its scalarized members share one virtual page.
// Keep the live frame's scalar map authoritative, so direct field writes
// and indirect accesses through a byte pointer always see the same bytes.
type recordView struct {
	object Object
	offset int
	mem    map[string]uint64
}

func (m *machine) bindRecord(o Object, mem map[string]uint64) {
	view := recordView{object: o, mem: mem}
	m.records[o.Name] = view
	for _, name := range o.Members {
		m.records[name] = view
		if !o.Union {
			view.offset += m.widths[name]
		}
	}
}

func (m *machine) recordAccess(r recordView, offset, n int, write bool, x uint64) uint64 {
	var result uint64
	for _, name := range r.object.Members {
		start := m.records[name].offset
		for k := max(offset, start); k < min(offset+n, start+m.widths[name]); k++ {
			src := 8 * (k - offset)
			dst := 8 * (k - start)
			if write {
				r.mem[name] = r.mem[name]&^(255<<dst) | uint64(byte(x>>src))<<dst
			} else {
				result |= uint64(byte(r.mem[name]>>dst)) << src
			}
		}
	}
	return result
}

// Each union view shares the low bytes of every other member. An
// assignment through a narrow view leaves the other bytes unchanged.
func (m *machine) store(mem map[string]uint64, name string, value uint64) {
	if r, ok := m.records[name]; ok && r.object.Union {
		m.recordAccess(r, 0, m.widths[name], true, value)
		return
	}
	mem[name] = value
}

// Consecutive virtual pages of a large object share one base.
func (m *machine) page(base string) int {
	if page := slices.Index(m.pages, base); page >= 0 {
		return page
	}
	page := len(m.pages)
	size := max(len(m.tables[base]), len(m.arrays[base]), m.records[base].object.Size)
	for range max(1, (size+255)/256) {
		m.pages = append(m.pages, base)
	}
	return page
}

func (m *machine) pointerTag(base string) int {
	if m.far && m.tables[base] == nil {
		return 0xfe0000
	}
	return 0
}

func (m *machine) address(base string, offset int) uint64 {
	if r, ok := m.records[base]; ok {
		base = r.object.Name
		offset += r.offset
	}
	return uint64(m.pointerTag(base) + (m.page(base)+1)<<8 + offset)
}

func newMachine(p *Program) *machine {
	m := &machine{far: p.FarPointers, funcs: map[string]Func{}, volatile: map[string]bool{}, mem: map[string]uint64{}, budget: 10000}
	m.tables = map[string][]byte{}
	m.arrays = map[string][]byte{}
	m.records = map[string]recordView{}
	m.widths = map[string]int{}
	register := func(vars []Global) {
		for _, v := range vars {
			m.widths[v.Name] = scalarSize(v.Type)
			m.volatile[v.Name] = v.Volatile
		}
	}
	register(p.Globals)
	for _, o := range p.Objects {
		if o.Array {
			m.arrays[o.Name] = make([]byte, o.Size)
		} else {
			m.bindRecord(o, m.mem)
		}
	}
	for _, t := range p.Tables {
		m.tables[t.Name] = t.Data
	}
	resolve := func(name string, data []byte) []byte {
		for _, r := range p.Addresses {
			if r.Destination != name {
				continue
			}
			data = slices.Clone(data)
			address := m.address(r.Base, r.Addend)
			for k := range p.pointerType().Width() {
				data[r.Offset+k] = byte(address >> (8 * k))
			}
		}
		return data
	}
	for name, data := range p.Initial {
		data = resolve(name, data)
		if array, ok := m.arrays[name]; ok {
			copy(array, data)
			continue
		}
		fields := []string{name}
		if record, ok := m.records[name]; ok {
			fields = record.object.Members
		}
		for _, field := range fields {
			offset := m.records[field].offset
			for k := range m.widths[field] {
				m.mem[field] |= uint64(data[offset+k]) << (8 * k)
			}
		}
	}
	for _, t := range p.Tables {
		m.tables[t.Name] = resolve(t.Name, t.Data)
	}
	for _, f := range p.Funcs {
		m.funcs[f.Name] = f
		register(f.Locals)
	}
	return m
}

var timeout = errors.New("instruction budget exhausted")

func (m *machine) run(name string, params ...uint64) (uint64, error) {
	f := m.funcs[name]
	v := make([]uint64, len(f.Temps))
	locals := map[string]uint64{}
	for _, local := range f.Locals {
		locals[local.Name] = 0
	}
	// Frame names are program-unique and the lowered call graph is acyclic.
	// Keep the caller's objects visible while a callee holds their addresses.
	for _, o := range f.Objects {
		if o.Array {
			m.arrays[o.Name] = make([]byte, o.Size)
			defer delete(m.arrays, o.Name)
		} else {
			m.bindRecord(o, locals)
			defer delete(m.records, o.Name)
			for _, member := range o.Members {
				defer delete(m.records, member)
			}
		}
	}
	for pc := 0; ; pc++ {
		if m.budget == 0 {
			return 0, timeout
		}
		m.budget--
		i := f.Code[pc]
		var result uint64
		switch i.Op {
		case OpConst:
			result = i.Value
		case OpConv:
			result = uint64(signedValue(v[i.X], f.Temps[i.X]))
		case OpAddr:
			// Reserve page zero for null and use a virtual page per object.
			result = m.address(i.Name, int(v[i.X]))
			if len(m.pages) > 255 {
				return 0, fmt.Errorf("interpreter address space exhausted")
			}
		case OpLoad:
			local, auto := locals[i.Name]
			if auto {
				result = local
			} else {
				result = m.mem[i.Name]
			}
			if m.volatile[i.Name] {
				if !auto && m.read != nil {
					var err error
					result, err = m.read(i.Name)
					if err != nil {
						return 0, err
					}
				}
				m.trace = append(m.trace, access{i.Name, false, result})
			}
		case OpStore:
			if _, ok := locals[i.Name]; ok {
				m.store(locals, i.Name, v[i.X])
			} else {
				m.store(m.mem, i.Name, v[i.X])
			}
			if m.volatile[i.Name] {
				m.trace = append(m.trace, access{i.Name, true, v[i.X]})
			}
			continue
		case OpNop:
			continue
		case OpJmp:
			pc = i.Target - 1
			continue
		case OpJz:
			if v[i.X] == 0 {
				pc = i.Target - 1
			}
			continue
		case OpRet:
			if i.X < 0 {
				return 0, nil
			}
			return v[i.X], nil
		case OpCall:
			var err error
			args := make([]uint64, len(i.Args))
			for k, arg := range i.Args {
				args[k] = v[arg]
			}
			result, err = m.run(i.Name, args...)
			if err != nil {
				return 0, err
			}
			if i.Dst < 0 {
				continue
			}
		case OpParam:
			result = params[i.Value]
		case OpALoad, OpAStore, OpIndLoad, OpIndStore, OpLookup:
			write := i.Op == OpAStore || i.Op == OpIndStore
			index, value := i.X, i.Dst
			if write {
				index, value = i.Y, i.X
			}
			base, k := i.Name, int(v[index])
			if i.Op == OpIndLoad || i.Op == OpIndStore {
				page := k >> 8 & 255
				if page == 0 || page > len(m.pages) {
					return 0, fmt.Errorf("invalid pointer %x", k)
				}
				base = m.pages[page-1]
				if m.far && k&0xff0000 != m.pointerTag(base) {
					return 0, fmt.Errorf("invalid pointer tag %x for %s", k, base)
				}
				k &= 65535
				k -= (m.page(base) + 1) << 8
			}
			n := f.Temps[value].Width()
			if r, ok := m.records[base]; ok {
				k += r.offset
				if k < 0 || k > r.object.Size-n {
					return 0, fmt.Errorf("out-of-bounds %d-byte access at offset %d in %s", n, k, r.object.Name)
				}
				if write {
					m.recordAccess(r, k, n, true, v[i.X])
					continue
				}
				result = m.recordAccess(r, k, n, false, 0)
				break
			}
			data := m.arrays[base]
			if tab, ok := m.tables[base]; ok {
				if write {
					return 0, fmt.Errorf("write to CODE table %s", base)
				}
				data = tab
			}
			if k < 0 || k > len(data)-n {
				return 0, fmt.Errorf("out-of-bounds %d-byte access at offset %d in %s", n, k, base)
			}
			if write {
				result = v[i.X]
				for j := range n {
					data[k+j] = byte(result >> (8 * j))
				}
			} else {
				for j := range n {
					result |= uint64(data[k+j]) << (8 * j)
				}
			}
			if m.volatile[base] {
				m.trace = append(m.trace, access{fmt.Sprintf("%s[%d]", base, k/n), write, result})
			}
			if write {
				continue
			}
		case OpAnd:
			result = v[i.X] & v[i.Y]
		case OpOr:
			result = v[i.X] | v[i.Y]
		case OpXor:
			result = v[i.X] ^ v[i.Y]
		case OpShl, OpShr:
			if v[i.Y] >= uint64(8*scalarSize(f.Temps[i.X])) {
				return 0, fmt.Errorf("invalid shift by %d", v[i.Y])
			}
			switch {
			case i.Op == OpShl:
				result = v[i.X] << v[i.Y]
			case f.Temps[i.X].Signed():
				result = uint64(signedValue(v[i.X], f.Temps[i.X]) >> v[i.Y])
			default:
				result = v[i.X] >> v[i.Y]
			}
		case OpMul:
			result = v[i.X] * v[i.Y]
		case OpDiv, OpMod:
			if v[i.Y] == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			x, y := signedValue(v[i.X], f.Temps[i.X]), signedValue(v[i.Y], f.Temps[i.Y])
			if divisionOverflow(f.Temps[i.X], x, y) {
				return 0, fmt.Errorf("signed division overflow")
			}
			if !f.Temps[i.X].Signed() {
				if i.Op == OpDiv {
					result = v[i.X] / v[i.Y]
				} else {
					result = v[i.X] % v[i.Y]
				}
			} else if i.Op == OpDiv {
				result = uint64(x / y)
			} else {
				result = uint64(x % y)
			}
		case OpAdd:
			result = v[i.X] + v[i.Y]
		case OpSub:
			result = v[i.X] - v[i.Y]
		default:
			x, y := signedValue(v[i.X], f.Temps[i.X]), signedValue(v[i.Y], f.Temps[i.Y])
			if f.Temps[i.X] == UlongLong {
				// Rebase the comparison on the unsigned ordering.
				x ^= -1 << 63
				y ^= -1 << 63
			}
			yes, ok := map[string]bool{"eq": x == y, "ne": x != y, "lt": x < y, "gt": x > y, "le": x <= y, "ge": x >= y}[i.Op.String()]
			if !ok {
				return 0, fmt.Errorf("unknown instruction %s", i.Op)
			}
			if yes {
				result = 1
			}
		}
		result &= 1<<(8*f.Temps[i.Dst].Width()) - 1
		v[i.Dst] = result
	}
}
