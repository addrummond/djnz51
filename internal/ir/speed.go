package ir

import (
	"fmt"
	"slices"
)

// SpeedRegion follows an annotated statement through IR copies. Key is
// independent of line numbers. A negative budget permits any fitting image.
type SpeedRegion struct {
	Key           string
	Level, Budget int
	Local, Memory bool
}

// SpeedSite identifies an optional rewrite by its original instruction index.
// A loop's PC is its back edge. Keep the choice independent of source lines
// so line-only edits can reuse the linked image.
type SpeedSite struct {
	Function, Kind string
	PC, Trips      int
	Region         string `json:",omitempty"`
}

func (p *Program) SpeedSites() []SpeedSite  { return p.speedSites(false) }
func (p *Program) RegionSites() []SpeedSite { return p.speedSites(true) }
func (p *Program) speedSites(regions bool) []SpeedSite {
	defs := map[string]Func{}
	for _, f := range p.Funcs {
		defs[f.Name] = f
	}
	var sites []SpeedSite
	for _, f := range p.Funcs {
		if f.Hot == 0 && !regions {
			continue
		}
		constants := map[int]uint64{}
		seen := map[string]bool{}
		for pc, i := range f.Code {
			if i.Op == OpConst {
				constants[i.Dst] = i.Value
			}
			level, key := f.Hot, ""
			if regions {
				if i.Region == nil {
					continue
				}
				level, key = i.Region.Level, i.Region.Key
				if level >= 2 && !seen[key] {
					seen[key] = true
					for _, kind := range []string{"local code", "memory"} {
						sites = append(sites, SpeedSite{Function: f.Name, PC: pc, Kind: kind, Region: key})
					}
				}
			} else if i.Region != nil {
				continue
			}
			switch i.Op {
			case OpMul:
				_, cx := constants[i.X]
				_, cy := constants[i.Y]
				if f.Temps[i.Dst].Width() == 4 && !cx && !cy {
					sites = append(sites, SpeedSite{f.Name, "multiply", pc, 0, key})
				}
			case OpShr, OpShl:
				n, constant := constants[i.Y]
				width := f.Temps[i.X].Width()
				// A one-bit left shift already uses a single carry chain.
				// A narrowing right shift has a separate fast form.
				if i.Op == OpShl && n == 1 {
					continue
				}
				variable := !constant && (width == 2 || width == 4) && (i.Op == OpShl || !f.Temps[i.X].Signed())
				if variable {
					sites = append(sites, SpeedSite{f.Name, "variable shift", pc, 0, key})
				} else if n%8 != 0 && n < uint64(8*width) {
					sites = append(sites, SpeedSite{f.Name, "shift", pc, 0, key})
				}
			case OpCall:
				if level >= 2 && inlineLeaf(defs[i.Name]) {
					sites = append(sites, SpeedSite{f.Name, "inline", pc, 0, key})
				}
			case OpJmp, OpJz:
				if level >= 3 && i.Target < pc {
					if l := analyzeLoop(f, pc); l != nil && len(l.values) > 1 {
						full := l.canUnroll()
						if full {
							sites = append(sites, SpeedSite{f.Name, "loop", pc, len(l.values), key})
						}
						// Limit extra links to budgeted regions and bodies
						// that exceed the full expansion limit.
						if (!full || i.Region != nil && i.Region.Budget >= 0) && l.canPair(f) {
							sites = append(sites, SpeedSite{f.Name, "loop pair", pc, len(l.values), key})
						}
					}
				}
			}
		}
	}
	return sites
}

// A straight-line leaf has no control-flow join across which the caller's
// live temporaries would need spilling. Exclude frame objects and assembly
// with private operand storage. Each param reads an already evaluated value.
func inlineLeaf(f Func) bool {
	if f.Hot != 0 || f.Recursion != nil || len(f.Locals) != 0 || len(f.Code) == 0 || f.Code[len(f.Code)-1].Op != OpRet {
		return false
	}
	for _, i := range f.Code[:len(f.Code)-1] {
		switch i.Op {
		case OpCall, OpJmp, OpJz, OpRet, OpAsm, OpAsmOut:
			return false
		}
	}
	return true
}

// Costing also needs loops outside unrolling sites, including nested
// loops and larger counts. For hot loops with returns, price the path
// that completes all iterations. The count is only a cost estimate.
func (p *Program) WithLoopCounts() *Program {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	for j, f := range p.Funcs {
		copied := false
		for pc, i := range f.Code {
			if (i.Op != OpJmp && i.Op != OpJz) || i.Target >= pc || i.Trips > 0 {
				continue
			}
			l := traceCountedLoop(f, pc, 4096)
			if l == nil || len(l.values) < 2 || l.exits || l.returns && !hotLoop(f, i) {
				continue
			}
			if !copied {
				q.Funcs[j].Code = slices.Clone(f.Code)
				copied = true
			}
			q.Funcs[j].Code[pc].Trips = len(l.values)
			changed = true
		}
	}
	if !changed {
		return p
	}
	return &q
}

func (l *countedLoop) canUnroll() bool {
	return !l.exits && !l.cycle && (l.latch-l.body)*len(l.values) <= 8192
}

func hotLoop(f Func, i Inst) bool {
	if i.Region != nil {
		return i.Region.Level >= 3
	}
	return f.Hot >= 3
}

// Pair complete iterations of a top-tested loop. Replacing the tests
// must not discard an update of the original counter. Each copy keeps
// its own update, continue targets and returns.
func (l *countedLoop) canPair(f Func) bool {
	if l.exits || l.cycle || len(l.values) < 4 || len(l.values)%2 != 0 || l.end-l.body > 4096 ||
		l.head != f.Code[l.end].Target || l.head >= l.body || l.latch >= l.end || f.Code[l.end].Op != OpJmp {
		return false
	}
	for _, i := range f.Code[l.head:l.body] {
		if i.Op == OpStore {
			return false
		}
	}
	for _, i := range f.Code[l.body:l.end] {
		if i.Op == OpParam {
			return false
		}
	}
	return true
}

// In a fully unrolled byte scan, test successive bits of the original
// byte. Keep a single final shift so the value after the loop is exact.
func (l *countedLoop) bitScan(p *Program, f Func) bool {
	if len(l.values) > 8 || l.latch-l.body < 11 || l.returns {
		return false
	}
	test, update := f.Code[l.body:l.body+5], f.Code[l.latch-6:l.latch]
	name := test[0].Name
	// Integer promotions produce (int)byte & 1 and (int)byte >> 1.
	match := func(c []Inst, op Operation) bool {
		return c[0].Op == OpLoad && c[0].Name == name && f.Temps[c[0].Dst] == Byte &&
			c[1].Op == OpConst && c[1].Value == 1 && f.Temps[c[1].Dst] == Int &&
			c[2].Op == OpConv && c[2].X == c[0].Dst && f.Temps[c[2].Dst] == Int &&
			c[3].Op == op && c[3].X == c[2].Dst && c[3].Y == c[1].Dst && c[4].X == c[3].Dst
	}
	if !match(test, OpAnd) || test[4].Op != OpJz || !match(update, OpShr) ||
		update[4].Op != OpConv || f.Temps[update[4].Dst] != Byte || update[5].Op != OpStore ||
		update[5].Name != name || update[5].X != update[4].Dst || name == l.local.Name {
		return false
	}
	if p.PrivateScalars()[name] != f.Name {
		return false
	}
	// No other observations or edges skipping the shift. A jump to its
	// first instruction lands at the end of a shortened copy.
	uses := make([]int, len(f.Temps))
	for pc := range f.Code {
		i := &f.Code[pc]
		if pc >= l.head && pc <= l.end && i.Name == name && pc != l.body && pc != l.latch-6 && pc != l.latch-1 {
			return false
		}
		if pc >= l.body && pc < l.latch && (i.Op == OpJmp || i.Op == OpJz) && (i.Target < l.body+5 || i.Target > l.latch-6) {
			return false
		}
		i.operands(func(x *int) { uses[*x]++ })
	}
	for _, seq := range [][]Inst{test[:4], update[:5]} {
		for _, i := range seq {
			if uses[i.Dst] != 1 {
				return false
			}
		}
	}
	return true
}

// Append a fragment with fresh temporary IDs. Arguments
// and the returned value retain the caller's IDs.
func (f *Func) copyBody(src Func, body []Inst, args []int, counter string, k uint64) ([]Inst, map[int]int) {
	ids := map[int]int{}
	out := slices.Clone(body)
	for j, v := range out {
		if v.Origin == "" && src.File != f.File {
			v.Origin = src.File
		}
		v.Args = slices.Clone(v.Args)
		v.operands(func(x *int) { *x = ids[*x] })
		if v.Op == OpParam && counter == "" {
			v.Op, v.X = OpConv, args[v.Value]
		}
		if v.Op == OpLoad && v.Name == counter {
			v.Op, v.Name, v.Value = OpConst, "", k
		}
		if v.definesTemp() {
			ids[v.Dst] = len(f.Temps)
			f.Temps = append(f.Temps, src.Temps[v.Dst])
			v.Dst = ids[v.Dst]
		}
		out[j] = v
	}
	return out, ids
}

// Apply one edit to a fresh program. The returned PC map preserves caller
// breakpoints and is composed with folding and layout by the backend.
func (p *Program) ApplySpeed(site SpeedSite) (*Program, []int) {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	j := slices.IndexFunc(q.Funcs, func(f Func) bool { return f.Name == site.Function })
	if j < 0 {
		return nil, nil
	}
	f := &q.Funcs[j]
	pc := site.PC
	if pc < 0 || pc >= len(f.Code) {
		return nil, nil
	}
	op := f.Code[pc]
	f.Temps = slices.Clip(f.Temps)
	start := pc
	var body []Inst
	switch site.Kind {
	case "multiply":
		if op.Op != OpMul || op.FastMultiply {
			return nil, nil
		}
		f.Code = slices.Clone(f.Code)
		f.Code[pc].FastMultiply = true
		return &q, nil
	case "shift", "variable shift":
		if (op.Op != OpShr && op.Op != OpShl) || op.FastShift {
			return nil, nil
		}
		f.Code = slices.Clone(f.Code)
		f.Code[pc].FastShift = true
		return &q, nil
	case "inline":
		i := slices.IndexFunc(p.Funcs, func(v Func) bool { return v.Name == op.Name })
		if op.Op != OpCall || i < 0 || !inlineLeaf(p.Funcs[i]) {
			return nil, nil
		}
		src := p.Funcs[i]
		ret := src.Code[len(src.Code)-1]
		var ids map[int]int
		body, ids = f.copyBody(src, src.Code[:len(src.Code)-1], op.Args, "", 0)
		if ret.X >= 0 {
			body = append(body, Inst{Op: OpConv, Dst: op.Dst, X: ids[ret.X], Line: op.Line, Origin: op.Origin})
		}
	case "loop pair":
		if !hotLoop(*f, op) || op.Op != OpJmp {
			return nil, nil
		}
		l := analyzeLoop(*f, pc)
		if l == nil || len(l.values) != site.Trips || !l.canPair(*f) {
			return nil, nil
		}
		start = l.head
		body = l.pairedBody(f, op, p.Listing)
	case "loop":
		if !hotLoop(*f, op) {
			return nil, nil
		}
		if op.Op != OpJmp && op.Op != OpJz {
			return nil, nil
		}
		l := analyzeLoop(*f, pc)
		if l == nil || !l.canUnroll() || len(l.values) != site.Trips || site.Trips < 2 {
			return nil, nil
		}
		start = l.head
		src := *f
		var info *Optimization
		if p.Listing {
			info = l.description(f, "unrolled")
		}
		payload := src.Code[l.body:l.latch]
		scan := l.bitScan(p, src)
		invert, word := l.invertedShift(p, src)
		for iter, v := range l.values {
			fragment := payload
			if scan && iter+1 < site.Trips {
				fragment = fragment[:len(fragment)-6]
			}
			part, _ := f.copyBody(src, fragment, nil, l.local.Name, v)
			if invert >= 0 {
				part[invert].Op = OpLt
			}
			if scan {
				part[1].Value <<= iter
				if iter+1 == site.Trips {
					part[len(part)-5].Value = uint64(site.Trips)
				}
			}
			if info != nil {
				copy := *info
				copy.Iteration = iter + 1
				copy.Values = info.Values[iter : iter+1]
				markOperations(part, &copy)
			}
			// Branches within a copy stay there. A continue or a jump
			// to the update advances directly to the next copy.
			for k, i := range part {
				if i.Op == OpJz || i.Op == OpJmp {
					dst := i.Target
					if dst == l.head && l.latch == l.end {
						dst = l.latch
					}
					part[k].Target = start + len(body) + dst - l.body
				}
			}
			body = append(body, part...)
		}
		if invert >= 0 {
			id := len(f.Temps)
			f.Temps = append(f.Temps, Uint, Uint, Uint)
			mask := uint64(1)<<min(site.Trips, 16) - 1
			at := payload[invert]
			body = append(body, Inst{Op: OpLoad, Dst: id, Name: word, Line: at.Line, Origin: at.Origin},
				Inst{Op: OpConst, Dst: id + 1, Value: mask, Line: at.Line, Origin: at.Origin},
				Inst{Op: OpXor, Dst: id + 2, X: id, Y: id + 1, Line: at.Line, Origin: at.Origin},
				Inst{Op: OpStore, Name: word, X: id + 2, Line: at.Line, Origin: at.Origin})
		}
		id := len(f.Temps)
		f.Temps = append(f.Temps, l.local.Type)
		body = append(body, Inst{Op: OpConst, Dst: id, Value: l.final, Line: op.Line, Origin: op.Origin},
			Inst{Op: OpStore, Name: l.local.Name, X: id, Line: op.Line, Origin: op.Origin})
	default:
		return nil, nil
	}
	for j := range body {
		if body[j].Region == nil {
			body[j].Region = op.Region
		}
	}
	mapping := make([]int, len(f.Code))
	for k := range mapping {
		mapping[k] = k
		if k >= start && k <= pc {
			mapping[k] = start
		}
		if k > pc {
			mapping[k] += len(body) - (pc - start + 1)
		}
	}
	f.Code = slices.Concat(f.Code[:start], body, f.Code[pc+1:])
	for i, v := range f.Code {
		if (i < start || i >= start+len(body)) && (v.Op == OpJmp || v.Op == OpJz) {
			f.Code[i].Target = mapping[v.Target]
		}
	}
	q.Unused = slices.Clone(p.Unused)
	if q.reachable(nil) != nil || q.Verify() != nil {
		return nil, nil
	}
	return &q, mapping
}

// A separate byte countdown leaves the original counter available to
// both copies, even when the caller observes its final value.
func (l *countedLoop) pairedBody(f *Func, back Inst, listing bool) []Inst {
	name := fmt.Sprintf("@pair.%s.%d", f.Name, len(f.Locals))
	f.Locals = append(slices.Clip(f.Locals), Global{Name: name, Type: Byte})
	count := len(l.values) / 2
	init, latch := f.byteCountdown(name, count, 0, 0, count)
	payload := f.Code[l.body:l.end]
	first := l.head + len(init)
	latch[len(latch)-1].Target = first
	latch[len(latch)-2].Target = first + 2*len(payload) + len(latch)
	for _, code := range [][]Inst{init, latch} {
		for k := range code {
			code[k].Line, code[k].Origin = back.Line, back.Origin
		}
	}
	body := init
	for copyIndex := range 2 {
		part, _ := f.copyBody(*f, payload, nil, "", 0)
		for k, i := range part {
			if i.Op == OpJz || i.Op == OpJmp {
				part[k].Target += l.head + len(body) - l.body
			}
		}
		if listing {
			markOperations(part, &Optimization{Kind: "loop pair", Header: f.Code[l.head].Line, Iteration: copyIndex + 1, Count: count})
		}
		body = append(body, part...)
	}
	return append(body, latch...)
}

// A subtraction produces x < y in carry. In a shift register filled
// with x >= y bits, collect the opposite polarity and flip the inserted
// bits once. Early returns may discard the private partial result.
func (l *countedLoop) invertedShift(p *Program, f Func) (int, string) {
	if len(l.values) < 8 {
		return -1, ""
	}
	c := f.Code
	for pc := l.body; pc+4 <= l.latch; pc++ {
		if c[pc].Op != OpGe || f.Temps[c[pc].X].real() || f.Temps[c[pc].Y].real() {
			continue
		}
		cmp, conv, join, store := c[pc], c[pc+1], c[pc+2], c[pc+3]
		if conv.Op != OpConv || conv.X != cmp.Dst || f.Temps[conv.Dst] != Uint ||
			(join.Op != OpOr && join.Op != OpAdd && join.Op != OpXor) || join.Y != conv.Dst || f.Temps[join.Dst] != Uint ||
			store.Op != OpStore || store.X != join.Dst || store.Name == l.local.Name {
			continue
		}
		def := f.TempDefinitions()
		shift := c[def[join.X]]
		if shift.Op != OpShl || f.Temps[shift.Dst] != Uint {
			continue
		}
		load, one := c[def[shift.X]], c[def[shift.Y]]
		if load.Op != OpLoad || load.Name != store.Name || f.Temps[load.Dst] != Uint || one.Op != OpConst || one.Value != 1 ||
			p.PrivateScalars()[store.Name] != f.Name {
			continue
		}
		// Every path to the latch must execute the same update once.
		// No other use may observe either the comparison or the word.
		uses := make([]int, len(f.Temps))
		for k, i := range c[l.head : l.end+1] {
			at := k + l.head
			if i.Name == store.Name && at != def[shift.X] && at != pc+3 {
				return -1, ""
			}
			if at >= l.body && at < l.latch && (i.Op == OpJz || i.Op == OpJmp) &&
				(i.Target < l.body || at < pc && i.Target > pc) {
				return -1, ""
			}
			i.operands(func(x *int) { uses[*x]++ })
		}
		if uses[load.Dst] == 1 && uses[shift.Dst] == 1 && uses[cmp.Dst] == 1 && uses[conv.Dst] == 1 && uses[join.Dst] == 1 {
			return pc - l.body, store.Name
		}
	}
	return -1, ""
}
