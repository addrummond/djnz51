package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// A selection replaces a closed expression and its consumer. Keep the
// original PCs for source maps and simulator breakpoints.
type selection struct {
	end  int
	emit emitter
}

type plan struct {
	deferWordArithmetic bool
	frames              *frameCache
	bounds              map[string]bound
	at                  map[int]selection
	folded              []bool
	direct              map[int]string
	divPairs            map[int]int
	sumTests            map[int]bool
}

func selectCode(f ir.Func, locations map[string]place.Location, volatile map[string]bool) plan {
	return selectWindows(f, locations, volatile, nil)
}

// The persisted bitmap identifies starts where a matcher succeeded.
// Re-run those matches to bind emitters, including adjacent indexed stores.
// Failed attempts have no side effects on subsequent windows.
func selectWindows(f ir.Func, locations map[string]place.Location, volatile map[string]bool, starts []byte) plan {
	p := plan{at: map[int]selection{}, folded: make([]bool, len(f.Temps)), direct: map[int]string{}}
	leaf := true
	uses := make([]int, len(f.Temps))
	last := make([]int, len(f.Temps))
	leaders := make([]bool, len(f.Code))
	var shared []bool
	for pc, i := range f.Code {
		switch i.Op {
		case ir.OpCall, ir.OpAsm:
			leaf = false
		case ir.OpJmp, ir.OpJz:
			if leaders[i.Target] {
				if shared == nil {
					shared = make([]bool, len(f.Code))
				}
				shared[i.Target] = true
			}
			leaders[i.Target] = true
		}
		operands(i, func(id int) { uses[id]++; last[id] = pc })
	}
	copies := selectCopies(f, locations)
	var cursor storeCursor
	// Grow one straight-line window at a time. A branch into its interior
	// or a shared value requires the ordinary lowering path.
	for start := 0; start < len(f.Code); start++ {
		if starts != nil && starts[start/8]&(1<<(start%8)) == 0 {
			continue
		}
		copyLoop := copies[start]
		end, emit := copyLoop.end, copyLoop.emit
		if emit == nil {
			end, emit = registerAccess(f, start, leaders, uses, locations, volatile)
		}
		if emit == nil {
			end, emit = counterChoice(f, start, leaders, shared, uses, locations, volatile)
		}
		if emit == nil {
			end, emit = biasedShift(f, start, leaders, shared, uses, locations, volatile)
		}
		if emit == nil {
			end, emit = shiftAndAdd(f, start, leaders, shared, uses, locations, volatile)
		}
		if emit == nil {
			end, emit = compact(f, start, leaders, uses, locations, volatile)
		}
		if emit == nil {
			end, emit = indexed(f, start, leaders, uses, locations, volatile, &cursor)
		}
		if emit != nil {
			p.at[start] = selection{end, emit}
			for _, i := range f.Code[start : end+1] {
				if i.Dst >= 0 && i.Op != ir.OpStore && i.Op != ir.OpAStore && i.Op != ir.OpJz && i.Op != ir.OpJmp && i.Op != ir.OpRet {
					p.folded[i.Dst] = true
				}
			}
			start = end
			continue
		}
		for end := start; end < len(f.Code) && end-start <= 18; end++ {
			if end > start && leaders[end] {
				break
			}
			i := f.Code[end]
			if i.Op == ir.OpALoad || i.Op == ir.OpAStore || ((i.Op == ir.OpLoad || i.Op == ir.OpStore) && locations[i.Name].Space != place.DATA) {
				break
			}
			// Register parameter selections require an entire byte
			// operand. Wider values arrive directly in frame slots.
			if i.Op == ir.OpJmp || i.Op == ir.OpParam && f.Temps[i.Dst] != ir.Byte {
				break
			}
			if i.Op == ir.OpJz || i.Op == ir.OpRet || i.Op == ir.OpStore {
				// Argument evaluation can leave a live temporary before
				// a store. Never fold it into an unrelated expression.
				code := f.Code[start : end+1]
				if !closed(code) {
					break
				}
				if emit := match(f, code, start, leaf, volatile); emit != nil {
					p.at[start] = selection{end, emit}
					for _, v := range f.Code[start:end] {
						p.folded[v.Dst] = true
					}
					start = end
				}
				break
			}
			if i.Dst < 0 || uses[i.Dst] != 1 {
				break
			}
		}
	}
	for pc, i := range f.Code {
		if (i.Op == ir.OpDiv || i.Op == ir.OpMod) && !p.folded[i.Dst] {
			if end := divisionPair(f, pc, leaders, uses, locations, volatile); end != 0 {
				if p.divPairs == nil {
					p.divPairs = map[int]int{}
				}
				p.divPairs[pc] = end
			}
		}
		// A sum compared with a promoted byte may only need the low
		// lane and carry. Lowering checks the final operand bounds.
		if i.Op != ir.OpAdd || pc+3 >= len(f.Code) || uses[i.Dst] != 1 || p.folded[i.Dst] {
			continue
		}
		conv, cmp, jump := f.Code[pc+1], f.Code[pc+2], f.Code[pc+3]
		if conv.Op != ir.OpConv || f.Temps[conv.X] != ir.Byte || uses[conv.Dst] != 1 || p.folded[conv.Dst] ||
			jump.Op != ir.OpJz || jump.X != cmp.Dst {
			continue
		}
		if cmp.Op == ir.OpLt && cmp.X == i.Dst && cmp.Y == conv.Dst || cmp.Op == ir.OpGt && cmp.Y == i.Dst && cmp.X == conv.Dst {
			if p.sumTests == nil {
				p.sumTests = map[int]bool{}
			}
			p.sumTests[pc] = true
		}
	}
	fuseUpdates(f, p, leaders, shared, volatile)
	// A verified temporary cannot cross the branch at the end of its block.
	// An immediately consumed comparison needs only flags, with no result slot.
	for pc, i := range f.Code[:len(f.Code)-1] {
		switch i.Op {
		case ir.OpEq, ir.OpNe, ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe:
			if j := f.Code[pc+1]; j.Op == ir.OpJz && j.X == i.Dst {
				p.folded[i.Dst] = true
			}
		}
	}
	// A single-use DATA value can stay at its original address until
	// the first possible write. Exclude stores as consumers because an
	// indexed or overlapping destination could clobber an unread lane.
	barrier := len(f.Code)
	for pc := len(f.Code) - 1; pc >= 0; pc-- {
		i := f.Code[pc]
		switch i.Op {
		case ir.OpAsm, ir.OpStore, ir.OpAStore, ir.OpIndStore:
			barrier = pc
		case ir.OpCall:
			// A discarded result needs no slot or copy from the return registers.
			if i.Dst >= 0 && uses[i.Dst] == 0 {
				p.folded[i.Dst] = true
			}
			// Argument setup reads from fixed locals and globals before
			// entering the callee. Its frame cannot overlap those objects.
			barrier = pc + 1
		case ir.OpLoad:
			id := i.Dst
			if !p.folded[id] && uses[id] == 1 && last[id] < barrier && locations[i.Name].Space == place.DATA && !volatile[i.Name] {
				p.direct[id] = i.Name
				p.folded[id] = true
			}
		}
	}
	// The next instruction stores the sole result. A direct, unaliased
	// destination can hold it throughout lowering. Each arithmetic lane
	// reads both inputs before writing the corresponding destination byte.
	for pc := 1; pc < len(f.Code); pc++ {
		dst := f.Code[pc]
		if dst.Op != ir.OpStore || locations[dst.Name].Space != place.DATA || volatile[dst.Name] {
			continue
		}
		x := f.Code[pc-1]
		if x.Dst != dst.X || p.folded[dst.X] || uses[dst.X] != 1 {
			continue
		}
		switch x.Op {
		case ir.OpConv, ir.OpAdd, ir.OpSub, ir.OpAnd, ir.OpOr, ir.OpXor, ir.OpCall, ir.OpLookup:
			p.direct[dst.X] = dst.Name
			p.folded[dst.X] = true
		}
	}
	return p
}

// MOV direct,direct performs one byte read and one byte write in order.
// Keep wider peripheral accesses on the ordinary path for latch ordering.
func registerAccess(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	x := &f.Code[pc]
	// A discarded volatile byte still needs its read, but no frame slot.
	if x.Op == ir.OpLoad && uses[x.Dst] == 0 && f.Temps[x.Dst].IsByte() && x.Atomic == nil {
		switch src := loc[x.Name]; src.Space {
		case place.DATA:
			return pc, func(a *Asm, data map[string]int, _ func(int) string) { a.emit(opMOVAD, data[x.Name]) }
		case place.SFR:
			return pc, func(a *Asm, _ map[string]int, _ func(int) string) { a.emit(opMOVAD, src.Address) }
		}
	}
	if pc+1 >= len(f.Code) || leaders[pc+1] {
		return 0, nil
	}
	y := &f.Code[pc+1]
	if x.Op == ir.OpConst || x.Op == ir.OpLoad && f.Temps[x.Dst] == ir.Byte {
		if end, emit := peripheralExpr(f, pc, leaders, uses, loc, vol); emit != nil {
			return end, emit
		}
	}
	if x.Op != ir.OpLoad || uses[x.Dst] != 1 || !f.Temps[x.Dst].IsByte() {
		return 0, nil
	}
	if y.Op != ir.OpStore || y.X != x.Dst {
		return 0, nil
	}
	src, dst := loc[x.Name], loc[y.Name]
	if src.Space == place.SFR && dst.Space == place.DATA {
		return pc + 1, func(a *Asm, data map[string]int, _ func(int) string) { a.emit(opMOVDD, data[y.Name], src.Address) }
	}
	if src.Space == place.DATA && dst.Space == place.SFR {
		return pc + 1, func(a *Asm, data map[string]int, _ func(int) string) { a.emit(opMOVDD, dst.Address, data[x.Name]) }
	}
	return 0, nil
}

// Capture just the operands needed by a successful match. Capturing a
// whole Inst or Func can cause heap allocations even on failed matches.
type emitter func(*Asm, map[string]int, func(int) string)

func match(f ir.Func, code []ir.Inst, pc int, leaf bool, volatile map[string]bool) emitter {
	last := code[len(code)-1]
	expr := code[:len(code)-1]
	if len(expr) == 0 {
		return nil
	}
	for _, i := range expr {
		if i.Dst >= 0 && (f.Temps[i.Dst].Width() > 2 || f.Temps[i.Dst] == ir.Sbyte) {
			return nil
		}
	}
	if emit := incrementBelow(f, expr, last, volatile); emit != nil {
		return emit
	}
	if emit := byteComparisonShift(f, expr, last, volatile, false); emit != nil {
		return emit
	}
	if emit := shiftInBit(f, expr, last, volatile); emit != nil {
		return emit
	}
	if emit := wordImmediate(f, expr, last, volatile, pc); emit != nil {
		return emit
	}
	if emit := carrySum(f, expr, last); emit != nil {
		return emit
	}
	if emit := bytePair(f, expr, last, volatile); emit != nil {
		return emit
	}
	if emit := laneTransfer(f, expr, last, volatile); emit != nil {
		return emit
	}
	if emit := narrowRight(f, expr, last, pc); emit != nil {
		return emit
	}
	if last.Op == ir.OpStore && f.Temps[last.X] == ir.Byte {
		if emit := callStore(f, expr, last); emit != nil {
			return emit
		}
		return byteStore(expr, last)
	}
	// The C comparison yields int. Only a final narrowing conversion
	// permits the byte return convention here.
	returning := last.Op == ir.OpRet && f.Ret == ir.Byte
	if last.Op == ir.OpJz {
		if emit := orderedBranch(f, expr, last); emit != nil {
			return emit
		}
	}
	if returning {
		if leaf && len(f.Params) <= registerArgs {
			if emit := leafReturn(expr, last.X, pc); emit != nil {
				return emit
			}
		}
		if len(expr) != 5 || expr[4].Op != ir.OpConv || expr[4].Dst != last.X {
			return nil
		}
		last.X = expr[4].X
		expr = expr[:4]
	}
	if last.Op == ir.OpJz || returning {
		name, value, equal, ok := byteTest(f, expr, last.X)
		if ok {
			target := last.Target
			return func(a *Asm, data map[string]int, label func(int) string) {
				a.emit(opMOVAD, data[name])
				if value != 0 {
					a.emit(opXRLI, value)
				}
				branch := opJZ
				if equal {
					branch = opJNZ
				}
				if returning {
					end := label(pc) + ".return"
					a.emit(opMOVRI, 6, 0)
					a.jump(branch, end)
					a.emit(opMOVRI, 6, 1)
					a.Label(end)
					a.emit(opRET)
				} else {
					a.jump(branch, label(target))
				}
			}
		}
	}
	return nil
}

// Fold only direct internal RAM accesses. INC/DEC read and write the
// same byte once, and the final conversion discards any carry or borrow.
func byteStore(e []ir.Inst, store ir.Inst) emitter {
	first := e[0]
	if len(e) == 1 && first.Dst == store.X && first.Op == ir.OpLoad {
		src, dst := first.Name, store.Name
		return func(a *Asm, data map[string]int, _ func(int) string) {
			a.emit(opMOVDD, data[dst], data[src])
		}
	}
	narrow := e[len(e)-1]
	if narrow.Op != ir.OpConv || narrow.Dst != store.X {
		return nil
	}
	if len(e) == 2 && first.Op == ir.OpConst && narrow.X == first.Dst {
		dst, value := store.Name, first.Value
		return func(a *Asm, data map[string]int, _ func(int) string) {
			a.emit(opMOVDI, data[dst], int(byte(value)))
		}
	}
	if len(e) == 5 && first.Op == ir.OpLoad && first.Name == store.Name &&
		e[1].Op == ir.OpConst && e[1].Value == 1 && e[2].Op == ir.OpConv && e[2].X == first.Dst &&
		(e[3].Op == ir.OpAdd || e[3].Op == ir.OpSub) && e[3].X == e[2].Dst && e[3].Y == e[1].Dst && narrow.X == e[3].Dst {
		dst, operation := store.Name, e[3].Op
		return func(a *Asm, data map[string]int, _ func(int) string) {
			op := opINC
			if operation == ir.OpSub {
				op = opDEC
			}
			a.emit(op, data[dst])
		}
	}
	return nil
}

// byteTest recognizes a byte in truth context or a promoted byte compared
// with a literal. XOR preserves the zero test and lets the assembler expand
// either branch polarity when the destination is distant.
func byteTest(f ir.Func, e []ir.Inst, result int) (name string, value int, equal, ok bool) {
	if len(e) == 1 && e[0].Op == ir.OpLoad && e[0].Dst == result && f.Temps[result] == ir.Byte {
		return e[0].Name, 0, false, true
	}
	if len(e) != 4 {
		return
	}
	load, c, promote, cmp := e[0], e[1], e[2], e[3]
	if c.Op == ir.OpLoad {
		load, c = c, load
	}
	if load.Op != ir.OpLoad || f.Temps[load.Dst] != ir.Byte || c.Op != ir.OpConst || c.Value > 255 ||
		promote.Op != ir.OpConv || promote.X != load.Dst || cmp.Dst != result ||
		(cmp.Op != ir.OpEq && cmp.Op != ir.OpNe) {
		return
	}
	if !(cmp.X == promote.Dst && cmp.Y == c.Dst || cmp.Y == promote.Dst && cmp.X == c.Dst) {
		return
	}
	return load.Name, int(c.Value), cmp.Op == ir.OpEq, true
}
