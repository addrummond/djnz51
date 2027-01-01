package ir

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Bypass forward jumps before marking reachable code. A reverse scan
// resolves each chain in one pass. Leave loop back edges shared so a
// single long jump can serve several short branches.
func (f *Func) threadJumps() {
	for pc := len(f.Code) - 1; pc >= 0; pc-- {
		i := f.Code[pc]
		if (i.Op != OpJz && i.Op != OpJmp) || i.Target <= pc {
			continue
		}
		if j := f.Code[i.Target]; j.Op == OpJmp && j.Target > i.Target {
			f.Code[pc].Target = j.Target
		}
	}
}

// trim drops dead tails after returns and unconditional branches, then
// renumbers targets. Keeping unused temporary IDs leaves other operands intact.
func (f *Func) trim() error { return f.trimMapped(nil) }

func (f *Func) trimMapped(mapping []int) error {
	f.threadJumps()
	live := make([]bool, len(f.Code))
	work := []int{0}
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if live[pc] {
			continue
		}
		live[pc] = true
		i := f.Code[pc]
		if i.Op == OpRet {
			if i.X < 0 && f.Ret != Void {
				return fmt.Errorf("control reaches end of non-void function %s", f.Name)
			}
			continue
		}
		if i.Op == OpJmp || i.Op == OpJz {
			work = append(work, i.Target)
		}
		if i.Op != OpJmp {
			work = append(work, pc+1)
		}
	}
	next := make([]int, len(f.Code))
	code := f.Code[:0]
	for pc, i := range f.Code {
		next[pc] = len(code)
		if live[pc] {
			code = append(code, i)
		}
	}
	for pc, i := range code {
		if i.Op == OpJmp || i.Op == OpJz {
			code[pc].Target = next[i.Target]
		}
	}
	for j, pc := range mapping {
		// Deleted instructions refer to the next live position, or the
		// final terminator when an entire tail disappeared.
		mapping[j] = min(next[min(pc, len(next)-1)], len(code)-1)
	}
	f.Code = code
	if len(f.Locals) > 0 {
		used := map[string]bool{}
		for _, i := range code {
			if i.Op == OpCall {
				for _, base := range i.Bases {
					used[base] = true
				}
			}
			if i.Op == OpAddr || i.Op == OpLoad || i.Op == OpStore || i.Op == OpALoad || i.Op == OpAStore {
				used[i.Name] = true
			}
		}
		// A live aggregate retains every member, including any padding
		// implied by unused fields and the widest view of a union.
		f.Objects = slices.DeleteFunc(f.Objects, func(o Object) bool {
			if !slices.ContainsFunc(o.Members, func(name string) bool { return used[name] }) {
				return true
			}
			for _, name := range o.Members {
				used[name] = true
			}
			return false
		})
		f.Locals = slices.DeleteFunc(f.Locals, func(v Global) bool { return !used[v.Name] })
	}
	return nil
}

// Each entry point owns a disjoint call graph. A helper reached from
// multiple roots might be preempted while its static frame is live.
func (p *Program) entryOwners(files map[string]string, beforeSpecialization bool) (map[string]string, error) {
	defs := map[string]*Func{}
	for k := range p.Funcs {
		defs[p.Funcs[k].Name] = &p.Funcs[k]
	}
	roots := append([]string{"main"}, p.ThreadRoots...)
	handlers := map[string]int{}
	for v, level := range p.IRQPriorities {
		if p.Interrupts[v] == "" || level < 0 {
			return nil, fmt.Errorf("invalid priority %d for interrupt vector %d", level, v)
		}
	}
	for _, v := range slices.Sorted(maps.Keys(p.Interrupts)) {
		name := p.Interrupts[v]
		if p.FirmwareIRQs {
			if v < 0 || v > 21 {
				return nil, fmt.Errorf("invalid firmware interrupt vector %d", v)
			}
		} else if v < 0 || v > 4 {
			return nil, fmt.Errorf("interrupt vector %d outside classic range 0..4", v)
		}
		if name == "main" {
			return nil, fmt.Errorf("main cannot be an interrupt handler")
		}
		if prev, ok := handlers[name]; ok {
			return nil, fmt.Errorf("duplicate interrupt handler %q on vectors %d and %d", name, prev, v)
		}
		f := defs[name]
		if f == nil || f.Internal || f.Ret != Void || len(f.Params) > 0 {
			return nil, fmt.Errorf("interrupt vector %d requires an external void %s(void) definition", v, name)
		}
		handlers[name] = v
		roots = append(roots, name)
	}
	if len(handlers) > 0 {
		for _, f := range p.Funcs {
			for _, i := range f.Code {
				if _, found := handlers[i.Name]; i.Op == OpCall && found {
					return nil, fmt.Errorf("%s%d:1: cannot call interrupt handler %s from %s", files[f.Name], i.Line, i.Name, f.Name)
				}
			}
		}
	}
	owners := map[string]string{}
	active := map[string]bool{}
	var path []string
	var visit func(string, string, int) error
	visit = func(name, file string, line int) error {
		if active[name] {
			if beforeSpecialization && name != "main" {
				// The linking pass lowers these edges after resolving
				// address bases and splitting interrupt contexts.
				p.hasCycles = true
				return nil
			}
			return fmt.Errorf("%s%d:1: recursion: %s", file, line, strings.Join(append(path, name), " -> "))
		}
		if owner, ok := owners[name]; ok {
			if len(path) > 0 && owner != path[0] && (!beforeSpecialization || name == "main") {
				return fmt.Errorf("%s%d:1: function %s shared by %s and %s", file, line, name, owner, path[0])
			}
			return nil
		}
		f := defs[name]
		if f == nil {
			if stdioName(name) {
				return fmt.Errorf("%s%d:1: missing [[djnz51::%s]] provider for %s", file, line, name, name)
			}
			return fmt.Errorf("%s%d:1: unresolved call to %s", file, line, name)
		}
		active[name] = true
		path = append(path, name)
		for _, i := range f.Code {
			if i.Op == OpCall {
				if err := visit(i.Name, files[name], i.Line); err != nil {
					return err
				}
			}
		}
		owners[name] = path[0]
		path = path[:len(path)-1]
		delete(active, name)
		return nil
	}
	for _, root := range roots {
		if err := visit(root, files[root], 1); err != nil {
			return nil, err
		}
	}
	return owners, nil
}

func (p *Program) reachable(files map[string]string) error {
	return p.filterReachable(files, false)
}

func (p *Program) filterReachable(files map[string]string, beforeSpecialization bool) error {
	owners, err := p.entryOwners(files, beforeSpecialization)
	if err != nil {
		return err
	}
	kept := p.Funcs[:0]
	for _, f := range p.Funcs {
		if _, ok := owners[f.Name]; ok {
			kept = append(kept, f)
		} else if f.DefinitionLine > 0 && f.EndLine >= f.DefinitionLine {
			p.Unused = append(p.Unused, UnusedFunction{f.File, f.Name, f.DefinitionLine, f.EndLine})
		}
	}
	p.Funcs = kept
	return nil
}

// Verify checks the backend contract. Temporaries never cross block boundaries,
// so a backend may recycle their storage after the final local use.
func (p *Program) Verify() error {
	globals := make(map[string]Type, len(p.Globals))
	funcs := make(map[string]*Func, len(p.Funcs))
	tables := map[string]bool{}
	for _, g := range p.Globals {
		if globals[g.Name] != Void || g.Type == Void || g.Type > UlongLong {
			return fmt.Errorf("invalid global %s", g.Name)
		}
		if r, ok := p.Registers[g.Name]; ok && (!g.Volatile || r.Type != g.Type || !r.valid() || r.Bit != p.Bools[g.Name] || p.Initial[g.Name] != nil) {
			return fmt.Errorf("invalid register %s", g.Name)
		}
		globals[g.Name] = g.Type
	}
	for name := range p.Registers {
		if globals[name] == Void {
			return fmt.Errorf("unknown register %s", name)
		}
	}
	arrays, err := checkObjects(p.Objects, globals)
	if err != nil {
		return err
	}
	for name, boolean := range p.Bools {
		if boolean && (globals[name] != Byte || arrays[name]) {
			return fmt.Errorf("invalid boolean %s", name)
		}
	}
	if len(p.Initial) > 0 {
		sizes := map[string]int{}
		for _, g := range p.Globals {
			sizes[g.Name] = scalarSize(g.Type)
		}
		for _, o := range p.Objects {
			for _, name := range o.Members {
				delete(sizes, name)
			}
			sizes[o.Name] = o.Size
		}
		for _, name := range slices.Sorted(maps.Keys(p.Initial)) {
			data := p.Initial[name]
			if len(data) == 0 || len(data) != sizes[name] || p.Bools[name] && data[0] > 1 {
				return fmt.Errorf("invalid initializer for %s", name)
			}
		}
	}
	codeSizes := map[string]int{}
	for _, t := range p.Tables {
		codeSizes[t.Name] = len(t.Data)
		if globals[t.Name] != Void || tables[t.Name] || len(t.Data) == 0 || len(t.Data) > maxCodeObject {
			return fmt.Errorf("invalid table %s", t.Name)
		}
		tables[t.Name] = true
	}
	ramSizes := map[string]int{}
	if len(p.Addresses) > 0 {
		for name, t := range globals {
			ramSizes[name] = t.Width()
		}
		for _, o := range p.Objects {
			offset := 0
			for _, name := range o.Members {
				ramSizes[name] = o.Size - offset
				if !o.Union {
					offset += globals[name].Width()
				}
			}
		}
	}
	for _, r := range p.Addresses {
		limit := ramSizes[r.Base]
		if tables[r.Base] {
			limit = codeSizes[r.Base]
		}
		size := max(len(p.Initial[r.Destination]), codeSizes[r.Destination])
		if r.Offset < 0 || r.Offset > size-p.pointerType().Width() || (globals[r.Base] == Void && !tables[r.Base]) || r.Addend < 0 || r.Addend > limit {
			return fmt.Errorf("invalid address initializer for %s referencing %s", r.Destination, r.Base)
		}
		if _, sfr := p.Registers[r.Base]; sfr {
			return fmt.Errorf("cannot take address of register %s", r.Base)
		}
	}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		if len(f.Params) > MaxParams || f.Name == "main" && len(f.Params) > 0 {
			return fmt.Errorf("invalid parameter count for %s", f.Name)
		}
		for _, typ := range f.Params {
			if typ == Void || typ > UlongLong {
				return fmt.Errorf("invalid parameter type for %s", f.Name)
			}
		}
		if _, ok := funcs[f.Name]; ok || tables[f.Name] || globals[f.Name] != Void || f.Ret > UlongLong {
			return fmt.Errorf("invalid function %s", f.Name)
		}
		funcs[f.Name] = f
	}
	if _, ok := funcs["main"]; !ok {
		return fmt.Errorf("missing main")
	}
	borrowed := p.borrowedArrays()
	recordTypes := map[string][]Type{}
	for _, o := range p.Objects {
		if len(o.RecordTypes) > 0 {
			recordTypes[o.Name] = o.RecordTypes
		}
	}
	localTypes := map[string]Type{}
	for _, f := range p.Funcs {
		for _, v := range f.Locals {
			localTypes[v.Name] = v.Type
		}
		for _, o := range f.Objects {
			if len(o.RecordTypes) > 0 {
				recordTypes[o.Name] = o.RecordTypes
			}
		}
	}
	localNames := map[string]bool{}
	for _, f := range p.Funcs {
		// Only the declaring function may access a local. Inlining can
		// transfer an existing local name into its caller.
		for _, v := range f.Locals {
			if v.Name == "" || localNames[v.Name] || globals[v.Name] != Void || tables[v.Name] || funcs[v.Name] != nil || v.Type == Void || v.Type > UlongLong {
				return fmt.Errorf("%s: invalid local %s", f.Name, v.Name)
			}
			localNames[v.Name] = true
			globals[v.Name] = v.Type
		}
		if len(f.Objects) > 0 {
			types := map[string]Type{}
			for _, v := range f.Locals {
				types[v.Name] = v.Type
			}
			localArrays, err := checkObjects(f.Objects, types)
			if err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
			maps.Copy(arrays, localArrays)
		}
		maps.Copy(arrays, borrowed[f.Name])
		for name := range borrowed[f.Name] {
			globals[name] = localTypes[name]
		}
		for _, i := range f.Code {
			if i.Op != OpCall {
				continue
			}
			for k, base := range i.Bases {
				if base != "" && (k >= len(i.Args) || !arrays[base] && !tables[base]) {
					return fmt.Errorf("%s: invalid array argument %s", f.Name, base)
				}
			}
		}
		if err := f.verify(globals, funcs, tables, arrays, recordTypes, p.pointerType()); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		for _, v := range f.Locals {
			delete(globals, v.Name)
			delete(arrays, v.Name)
		}
		for name := range borrowed[f.Name] {
			delete(globals, name)
			delete(arrays, name)
		}
	}
	if len(p.Interrupts) > 0 {
		return p.verifyInterrupts()
	}
	return nil
}

// Arrays and unions are shared as units. Distinct struct fields can
// have independent writers. Volatility preserves observable accesses
// but cannot make multi-instruction updates atomic.
func (p *Program) verifyInterrupts() error {
	files := map[string]string{}
	written := map[string]bool{}
	storage := map[string]string{}
	escaped := p.escapedGlobals()
	for _, g := range p.Globals {
		storage[g.Name] = g.Name
	}
	for _, o := range p.Objects {
		if o.Union || escaped[o.Members[0]] {
			for _, name := range o.Members {
				storage[name] = o.Name
			}
		}
	}
	// Loading an initialized pointer can expose its target to another
	// interrupt root even when the function never forms an address itself.
	targets := map[string][]string{}
	for _, r := range p.Addresses {
		base := storage[r.Base]
		if base == "" {
			continue
		}
		written[base] = true
		targets[r.Destination] = append(targets[r.Destination], base)
	}
	for _, o := range p.Objects {
		if len(targets[o.Name]) == 0 {
			continue
		}
		for _, m := range o.Members {
			if m != o.Name {
				targets[m] = targets[o.Name]
			}
		}
	}
	unsafe := map[string]bool{}
	for _, f := range p.Funcs {
		if f.File != "" {
			files[f.Name] = f.File + ":"
		}
		for _, i := range f.Code {
			if i.Op == OpStore || i.Op == OpAStore || i.Op == OpAddr {
				written[storage[i.Name]] = true
			}
		}
	}
	owners, err := p.entryOwners(files, false)
	if err != nil {
		return err
	}
	for _, g := range p.Globals {
		if !g.Volatile && written[storage[g.Name]] {
			unsafe[storage[g.Name]] = true
		}
	}
	access := map[string]string{}
	for _, f := range p.Funcs {
		root, ok := owners[f.Name]
		if !ok {
			return fmt.Errorf("function %s unreachable from any entry point", f.Name)
		}
		for _, i := range f.Code {
			switch i.Op {
			case OpAddr, OpLoad, OpStore, OpALoad, OpAStore:
				check := func(name string) error {
					if !unsafe[name] {
						return nil
					}
					if other, ok := access[name]; ok && other != root {
						return fmt.Errorf("%s%d:1: object %s shared by %s and %s must be volatile", files[f.Name], i.Line, name, other, root)
					}
					access[name] = root
					return nil
				}
				if err := check(storage[i.Name]); err != nil {
					return err
				}
				if i.Op == OpLoad || i.Op == OpALoad || i.Op == OpAddr {
					for _, to := range targets[i.Name] {
						if err := check(to); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func checkObjects(objects []Object, globals map[string]Type) (map[string]bool, error) {
	arrays := map[string]bool{}
	member := map[string]bool{}
	seen := map[string]bool{}
	for _, o := range objects {
		if o.Name == "" || seen[o.Name] || len(o.Members) == 0 || o.Size < 1 || o.Size > maxObjectSize {
			return nil, fmt.Errorf("invalid aggregate %q", o.Name)
		}
		seen[o.Name] = true
		if len(o.RecordTypes) > 0 {
			if !o.Array || globals[o.Name] != Byte {
				return nil, fmt.Errorf("invalid record array %s", o.Name)
			}
			for _, t := range o.RecordTypes {
				if t.Width() == 0 || t.Width() > o.Size {
					return nil, fmt.Errorf("invalid member type in %s", o.Name)
				}
			}
		}
		if o.Array {
			if o.Union || len(o.Members) != 1 || o.Members[0] != o.Name || globals[o.Name] == Void || o.Size%scalarSize(globals[o.Name]) != 0 || member[o.Name] {
				return nil, fmt.Errorf("invalid array %s", o.Name)
			}
			arrays[o.Name] = true
			member[o.Name] = true
			continue
		}
		size := 0
		for _, name := range o.Members {
			if globals[name] == Void || member[name] || !strings.HasPrefix(name, o.Name+".") {
				return nil, fmt.Errorf("invalid field %s in %s", name, o.Name)
			}
			member[name] = true
			if o.Union {
				size = max(size, scalarSize(globals[name]))
			} else {
				size += scalarSize(globals[name])
			}
		}
		if size != o.Size {
			return nil, fmt.Errorf("invalid size of %s", o.Name)
		}
	}
	return arrays, nil
}

func (f *Func) verify(globals map[string]Type, funcs map[string]*Func, tables, arrays map[string]bool, recordTypes map[string][]Type, pointerType Type) error {
	element := func(name string, t Type) bool {
		if types := recordTypes[name]; len(types) > 0 {
			return slices.Contains(types, t)
		}
		return globals[name] == t
	}
	n := len(f.Code)
	if n == 0 {
		return fmt.Errorf("empty body")
	}
	leaders := make([]bool, n+1)
	leaders[0] = true
	for pc, i := range f.Code {
		if i.Op == OpJmp || i.Op == OpJz {
			if i.Target < 0 || i.Target >= n {
				return fmt.Errorf("bad branch at %d", pc)
			}
			leaders[i.Target] = true
		}
		if i.Op == OpJmp || i.Op == OpJz || i.Op == OpRet {
			leaders[pc+1] = true
		}
	}
	if op := f.Code[n-1].Op; op != OpRet && op != OpJmp {
		return fmt.Errorf("missing terminator")
	}
	def := make([]int, len(f.Temps))
	outputs := 0
	block := 0
	use := func(id int) Type {
		if id < 0 || id >= len(def) || def[id] != block {
			return Void
		}
		return f.Temps[id]
	}
	for pc, i := range f.Code {
		if outputs > 0 && (i.Op != OpAsmOut || leaders[pc]) {
			return fmt.Errorf("missing assembly result at %d", pc)
		}
		if leaders[pc] {
			block++
		}
		x, y := use(i.X), use(i.Y)
		dst := Void
		if i.Dst >= 0 && i.Dst < len(f.Temps) {
			dst = f.Temps[i.Dst]
		}
		valid, defines := false, false
		switch i.Op {
		case OpConst:
			defines = true
			valid = i.Value <= 1<<(8*dst.Width())-1
		case OpLoad:
			defines = true
			valid = !arrays[i.Name] && globals[i.Name] == dst
		case OpStore:
			valid = !arrays[i.Name] && x != Void && globals[i.Name] == x
		case OpAddr:
			defines = true
			valid = (x == Byte && !i.WideIndex || x == Uint && i.WideIndex) && dst == pointerType && (tables[i.Name] || arrays[i.Name] || globals[i.Name] != Void)
		case OpIndLoad:
			defines = true
			valid = x == pointerType && dst != Void
		case OpIndStore:
			valid = x != Void && y == pointerType && i.Dst == -1
		case OpALoad:
			defines = true
			valid = arrays[i.Name] && x >= Int && element(i.Name, dst)
		case OpAStore:
			valid = arrays[i.Name] && x != Void && element(i.Name, x) && y >= Int
		case OpConv:
			defines = true
			valid = x != Void
		case OpParam:
			defines = true
			valid = i.Value < uint64(len(f.Params)) && dst == f.Params[i.Value]
		case OpLookup:
			defines = true
			valid = tables[i.Name] && x >= Int && dst != Void
		case OpShl, OpShr:
			defines = true
			valid = x >= Int && y >= Int && dst == x
		case OpAdd, OpSub, OpAnd, OpOr, OpXor, OpMul, OpDiv, OpMod:
			defines = true
			valid = x >= Int && y == x && dst == x
		case OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
			defines = true
			valid = x >= Int && y == x && dst == Int
		case OpCall:
			fn, ok := funcs[i.Name]
			defines = ok && fn.Ret != Void
			valid = ok && (defines && dst == fn.Ret || !defines && i.Dst == -1) && len(i.Args) == len(fn.Params)
			for k, arg := range i.Args {
				valid = valid && use(arg) == fn.Params[k]
			}
		case OpRet:
			valid = f.Ret == Void && i.X == -1 || f.Ret != Void && x == f.Ret
		case OpJz:
			valid = x != Void
		case OpMetadata:
			valid = i.Label() != nil && len(i.Args) == 3 && i.Dst == -1
			for _, a := range i.Args {
				valid = valid && use(a) != Void && !use(a).real()
			}
		case OpRequire:
			valid = x != Void && i.Dst == -1
		case OpAsm:
			valid = i.Dst == -1 && i.Assembly() != nil
			// A named assembly operand is the bit consumed by JBC.
			if i.Name != "" {
				valid = valid && globals[i.Name] == Byte && !arrays[i.Name]
			}
			for _, arg := range i.Args {
				valid = valid && use(arg) == Byte
			}
			if valid {
				for _, v := range i.Assembly().Bindings {
					valid = valid && v.Input < len(i.Args)
					if v.Output >= 0 {
						valid = valid && v.Output == outputs
						outputs++
					}
				}
			}
		case OpAsmOut:
			defines = true
			valid = outputs > 0 && dst == Byte
			outputs--
		case OpNop:
			valid = i.Dst == -1
		case OpJmp:
			valid = true
		}
		if defines {
			if dst == Void || dst > UlongLong || def[i.Dst] != 0 {
				valid = false
			} else {
				def[i.Dst] = block
			}
		}
		if !valid {
			return fmt.Errorf("bad operands or opcode at %d (%s)", pc, i.Op)
		}
	}
	return nil
}
