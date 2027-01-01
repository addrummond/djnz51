package mcs51

import (
	"maps"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// need is the number of low bytes read by all consumers together. octet
// proves the entire value is in 0..255, independent of the consumer.
// Volatile accesses always retain their full width.
type demand struct {
	deferWordArithmetic bool
	deferred            bool
	reductions          map[int]reduction
	divisors            map[int]divisorWidth // Magnitude of the divisor at a word division.
	narrow              map[string]int
	signedByte          []bool
	need                []int
	octet               []bool
	max                 []bound
}

// Above the last possible nonzero operand byte, each limb computes
// 0 - 0 - borrow. The same borrow supplies every remaining result bit.
func (d *demand) subtractWidth(i ir.Inst) int {
	n := d.need[i.Dst]
	limit := max(d.max[i.X], d.max[i.Y])
	if n == 2 && d.deferWordArithmetic && limit <= 255 {
		d.deferred = true
		return n
	}
	for n > 1 && limit>>(8*(n-1)) == 0 {
		n--
	}
	return n
}

func (d demand) bytePair(i ir.Inst) bool { return d.octet[i.X] && d.octet[i.Y] }

func (d demand) bitwiseWidths(i ir.Inst) (int, int) {
	n := d.need[i.Dst]
	live := func(id int) int {
		w := n
		for w > 1 && d.max[id]>>(8*(w-1)) == 0 {
			w--
		}
		return w
	}
	x, y := live(i.X), live(i.Y)
	if i.Op == ir.OpAnd {
		return min(x, y), min(x, y)
	}
	return x, y
}

// Negative values can use a signed byte comparison. Never mix signed
// and unsigned byte domains: -1 and 255 have the same low byte.
func (d demand) byteComparison(i ir.Inst) bool {
	return d.bytePair(i) || d.signedByte[i.X] && d.signedByte[i.Y]
}

func (d demand) octetProduct(i ir.Inst) bool {
	return i.Op == ir.OpMul && (d.octet[i.X] || d.octet[i.Y])
}

// Verified temporaries are defined once before use in the same basic block.
// A second pass can propagate demand through private join slots.
func byteDemand(f ir.Func, bounds map[string]bound) demand {
	return placedDemand(f, bounds, nil)
}

// Single-space accesses need just the address bytes. Dispatch and
// escaped pointers also need the tag.
func placedDemand(f ir.Func, bounds map[string]bound, spaces map[int]spaceMask) demand {
	return plan{bounds: bounds}.byteDemand(f, spaces)
}

func (p plan) byteDemand(f ir.Func, spaces map[int]spaceMask) demand {
	// A selection fixes the typed body and emitter choices. Imported
	// bounds and pointer provenance can still differ across placements.
	c := p.frames
	if c == nil || len(f.Temps) == 0 {
		return p.computeDemand(f, spaces)
	}
	var scratch [128]byte
	key := appendBounds(scratch[:0], c.inputs, p.bounds)
	if len(spaces) > 0 {
		for pc, i := range f.Code {
			if i.Op == ir.OpIndLoad || i.Op == ir.OpIndStore {
				key = append(key, byte(spaces[pc]))
			}
		}
	}
	if cached, ok := c.demands.Load(string(key)); ok {
		return cached.(demand)
	}
	d := p.computeDemand(f, spaces)
	if c.owner == nil || c.owner.planBudget.admit(&c.owner.plans, int64(256+len(key)+len(f.Temps)*64), 192<<20) {
		c.demands.Store(string(key), d)
	}
	return d
}

func (p plan) computeDemand(f ir.Func, spaces map[int]spaceMask) demand {
	d := p.propagateDemand(f, nil, spaces)
	// Conditional joins use private, non-addressable slots. A slot can be
	// reused by several joins, so keep the maximum width of all its reads.
	// The first pass assumes full-width stores, a safe bound for nested joins.
	var slots map[string]int
	for _, i := range f.Code {
		if i.Op == ir.OpLoad && strings.HasPrefix(i.Name, "@conditional.") {
			if slots == nil {
				slots = make(map[string]int)
			}
			slots[i.Name] = max(slots[i.Name], d.need[i.Dst])
		}
	}
	if len(slots) > 0 {
		for _, i := range f.Code {
			if i.Op == ir.OpLoad && slots[i.Name] >= width(f.Temps[i.Dst]) {
				delete(slots, i.Name)
			}
		}
		if len(slots) > 0 {
			d = p.propagateDemand(f, slots, spaces)
		}
	}
	if len(spaces) > 0 {
		return p.cursorDemand(f, spaces, d)
	}
	return d
}

// An update such as cursor += 2 creates a cycle: a full-width store
// demands a full-width load, even if every dereference needs one byte.
// Try low-byte stores and accept only if all loads agree. The frame and
// calling convention still reserve the full C representation.
func (p plan) cursorDemand(f ir.Func, spaces map[int]spaceMask, original demand) demand {
	var defs []int
	var cursors map[string]int
	for pc, space := range spaces {
		i := f.Code[pc]
		if i.Op != ir.OpIndLoad || i.Name != "" || (space != internalSpace && space != externalSpace) {
			continue
		}
		if defs == nil {
			defs = f.TempDefinitions()
			cursors = map[string]int{}
		}
		if load := f.Code[defs[i.X]]; load.Op == ir.OpLoad {
			cursors[load.Name] = 1
		}
	}
	if len(cursors) == 0 {
		return original
	}
	// Only ordinary scalar locals are private. A selected expression
	// has its own emitter and does not consult byte demand.
	slots := map[string]int{}
	for _, l := range f.Locals {
		if !l.Volatile && cursors[l.Name] != 0 {
			slots[l.Name] = 1
		}
	}
	for _, o := range f.Objects {
		for _, name := range o.Members {
			delete(slots, name)
		}
	}
	end := -1
	for pc, i := range f.Code {
		if sel, ok := p.at[pc]; ok {
			end = sel.end
		}
		if pc <= end || i.Op == ir.OpAddr || i.Op == ir.OpAsm || i.Volatile || i.Atomic != nil {
			delete(slots, i.Name)
		}
		for _, base := range i.Bases {
			delete(slots, base)
		}
	}
	if len(slots) == 0 {
		return original
	}
	maps.Copy(slots, original.narrow)
	trial := p.propagateDemand(f, slots, spaces)
	for _, i := range f.Code {
		if i.Op == ir.OpLoad && slots[i.Name] > 0 && trial.need[i.Dst] > slots[i.Name] {
			return original
		}
	}
	return trial
}

func (p plan) propagateDemand(f ir.Func, narrow map[string]int, spaces map[int]spaceMask) demand {
	bounds := p.bounds
	d := demand{deferWordArithmetic: p.deferWordArithmetic, narrow: narrow, need: make([]int, len(f.Temps)), octet: make([]bool, len(f.Temps)), signedByte: make([]bool, len(f.Temps)), max: tempBounds(f, bounds)}
	for id, v := range d.max {
		d.need[id] = 1
		d.octet[id] = f.Temps[id] != ir.Sbyte && v <= 255
	}
	d.refine(f, bounds)
	use := func(id, n int) { d.need[id] = max(d.need[id], min(n, width(f.Temps[id]))) }
	full := func(id int) { use(id, width(f.Temps[id])) }
	for pc := len(f.Code) - 1; pc >= 0; pc-- {
		i := f.Code[pc]
		switch i.Op {
		case ir.OpConv, ir.OpShl:
			use(i.X, d.need[i.Dst])
		case ir.OpMul:
			n := d.need[i.Dst]
			if d.wordProduct(i) && !d.octetProduct(i) {
				n = 2
			}
			if !d.octet[i.X] {
				use(i.X, n)
			}
			if !d.octet[i.Y] {
				use(i.Y, n)
			}
		case ir.OpSub:
			n := d.subtractWidth(i)
			use(i.X, n)
			use(i.Y, n)
		case ir.OpAdd:
			if !d.bytePair(i) {
				use(i.X, d.need[i.Dst])
				use(i.Y, d.need[i.Dst])
			}
		case ir.OpAnd, ir.OpOr, ir.OpXor:
			// An AND only needs the lanes where both operands can be
			// nonzero. OR and XOR pass unmatched lanes through unchanged.
			nx, ny := d.bitwiseWidths(i)
			use(i.X, nx)
			use(i.Y, ny)
		case ir.OpShr:
			use(i.X, d.need[i.Dst])
			if !d.octet[i.X] {
				full(i.X)
			}
		case ir.OpEq, ir.OpNe, ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe:
			if !d.byteComparison(i) {
				full(i.X)
				full(i.Y)
			}
		case ir.OpDiv, ir.OpMod:
			switch d.reductions[i.Dst].kind {
			case "guard", "wrap", "increment":
			case "mask", "copy":
				use(i.X, d.need[i.Dst])
			default:
				if d.bytePair(i) {
					continue
				}
				full(i.X)
				full(i.Y)
			}
		case ir.OpJz:
			if !d.octet[i.X] {
				full(i.X)
			}
		case ir.OpLookup:
			if i.WideIndex && !d.octet[i.X] {
				use(i.X, 2)
			}
		case ir.OpAddr, ir.OpALoad:
			if i.WideIndex {
				use(i.X, 2)
			}
		case ir.OpIndLoad:
			if i.WideIndex || i.Name == "" && (spaces[pc] == externalSpace|wideExternal || spaces[pc] == codeSpace) {
				use(i.X, 2)
			} else if i.Name == "" && spaces[pc] != internalSpace && spaces[pc] != externalSpace {
				full(i.X)
			}
		case ir.OpIndStore:
			full(i.X)
			if i.WideIndex || i.Name == "" && spaces[pc] == externalSpace|wideExternal {
				use(i.Y, 2)
			} else if i.Name == "" && spaces[pc] != internalSpace && spaces[pc] != externalSpace {
				full(i.Y)
			}
		case ir.OpStore:
			if n := narrow[i.Name]; n > 0 {
				use(i.X, n)
			} else {
				full(i.X)
			}
		case ir.OpAStore:
			if i.WideIndex {
				use(i.Y, 2)
			}
			full(i.X)
		default:
			operands(i, full)
		}
	}
	return d
}

// Rotate the sign into carry. A - A - carry yields the fill byte
// regardless of the other bits, so the old accumulator can be discarded.
func signMask(a *Asm) {
	a.emit(opRLC)
	a.emit(opSUBB, acc)
}

// The low product byte depends only on the low operand bytes, even
// for signed inputs. Wider products and division require two octets.
func byteArithmetic(a *Asm, op ir.Operation, d, x, y, w, divisor int, literals []byte) {
	// A truncated product only needs the low byte of each factor.
	if op == ir.OpMul && w == 1 {
		twice := func(slot int) bool { return slot >= literalBase && literals[slot-literalBase] == 2 }
		if twice(x) {
			x, y = y, x
		}
		if twice(y) {
			a.emit(opMOVAD, x)
			a.emit(opADD, acc)
			a.emit(opMOVDA, d)
			return
		}
	}
	if divisor != 0 {
		a.emit(opMOVDI, 0xf0, divisor)
	} else {
		a.emit(opMOVDD, 0xf0, y)
	}
	a.emit(opMOVAD, x)
	if op == ir.OpMul {
		a.emit(opMULAB)
	} else {
		a.emit(opDIVAB)
	}
	if op == ir.OpMod {
		a.emit(opMOVDD, d, 0xf0)
	} else {
		a.emit(opMOVDA, d)
	}
	for k := 1; k < w; k++ {
		if k == 1 && op == ir.OpMul {
			a.emit(opMOVDD, d+k, 0xf0)
		} else {
			a.emit(opMOVDI, d+k, 0)
		}
	}
}

// n includes all input lanes needed for carries. Only w low lanes are
// consumed. A negative count denotes a shift count held in slot y.
func emitShift(a *Asm, here string, op ir.Operation, d, x, y, n, w, count int, signed, unroll bool) {
	right := op == ir.OpShr
	if count >= 0 && count%8 == 0 {
		// With in-place shifts, read the source lane before overwriting it.
		bytes := min(count/8, n)
		for j := range w {
			dst, src := w-1-j, w-1-j-bytes
			if right {
				dst, src = j, j+bytes
			}
			switch {
			case src >= 0 && src < n:
				if d+dst != x+src {
					a.emit(opMOVDD, d+dst, x+src)
				}
			case signed:
				a.emit(opMOVAD, x+n-1)
				signMask(a)
				a.emit(opMOVDA, d+dst)
			default:
				a.emit(opMOVDI, d+dst, 0)
			}
		}
		return
	}
	// A single byte spanning two lanes needs no sign fill. Select the
	// contributing bits before rotating them into place.
	bits := count % 8
	extract := w == 1 && bits >= 2 && bits <= 6 && count < 8*(n-1)
	nibbles := !signed && n == 2 && count == 4 && d != x+1
	if right && (extract || nibbles) {
		src := x + count/8
		a.emit(opMOVAD, src)
		a.emit(opXRL, src+1)
		a.emit(opANLI, (1<<bits)-1)
		a.emit(opXRL, src)
		shiftMasked(a, -bits, 255)
		a.emit(opMOVDA, d)
		if w == 2 {
			a.emit(opMOVAD, x+1)
			a.emit(opSWAP_A)
			a.emit(opANLI, 15)
			a.emit(opMOVDA, d+1)
		}
		return
	}
	// For unsigned shifts one bit short of a byte boundary, walk
	// backwards through the surviving lanes. Carry transfers the high
	// (low for left shifts) bit from the neighboring byte.
	if !signed && (right || n == w) && n > 1 && count > 0 && count < 8*n && count%8 == 7 && (x == d || d+w <= x || x+n <= d) {
		skip := count / 8
		lanes := min(w, n-skip)
		for j := 0; j <= lanes; j++ {
			src, dst, rot := skip+j, j-1, opRLC
			if !right {
				src, dst, rot = n-1-skip-j, w-j, opRRC
			}
			if src < 0 || src >= n {
				a.emit(opCLR_A)
			} else {
				a.emit(opMOVAD, x+src)
			}
			if j == 0 && right {
				a.emit(opADD, acc)
			} else {
				a.emit(rot)
			}
			if j > 0 {
				a.emit(opMOVDA, d+dst)
			}
		}
		for j := lanes; j < w; j++ {
			dst := j
			if !right {
				dst = w - 1 - j
			}
			a.emit(opMOVDI, d+dst, 0)
		}
		return
	}
	// Only the top source byte contributes to the low result byte.
	if right && w == 1 && n > 1 && count > 8*(n-1) && count < 8*n {
		a.emit(opMOVAD, x+n-1)
		steps := count % 8
		if signed && steps <= 2 {
			for range steps {
				a.emit(opMOVCBIT, 0xe7)
				a.emit(opRRC)
			}
		} else {
			// Bias signed bytes into unsigned order, then remove the shifted bias.
			if signed {
				a.emit(opXRLI, 128)
			}
			shiftMasked(a, -steps, 255>>steps)
			if signed {
				a.emit(opADDI, 256-(128>>steps))
			}
		}
		a.emit(opMOVDA, d)
		return
	}
	if n == 1 && count > 0 && count < 8 && !signed {
		a.emit(opMOVAD, x)
		shift := count
		mask := byte(255 << count)
		if right {
			shift = -count
			mask = 255 >> count
		}
		shiftMasked(a, shift, mask)
		a.emit(opMOVDA, d)
		return
	}
	// Two logical word steps avoid setting up R0 and copying the
	// source into a loop counter's working area. Keep overlapping
	// partial moves on the ordinary low-to-high copy path.
	if right && !signed && n == 2 && count == 2 && d != x-1 {
		unroll = true
	}
	if unroll && count > 1 {
		// Propagate carry through every lane until the last iteration.
		// Only that iteration may discard unused high result bytes.
		for k := range count {
			lanes := n
			if k == count-1 {
				lanes = w
			}
			emitShift(a, here, op, d, x, y, n, lanes, 1, signed, false)
			x = d
		}
		return
	}
	if count != 1 {
		if d != x {
			for k := range n {
				a.emit(opMOVDD, d+k, x+k)
			}
		}
		x = d
		if count < 0 {
			a.emit(opMOVAD, y)
			if unroll && !signed && (n == 2 || n == 4) {
				// MOV direct,direct and MOV direct,#imm preserve A.
				// Clear only the count bits consumed by whole-byte moves.
				for bit := 3; 1<<bit < 8*n; bit++ {
					next := here + ".byte"
					if bit == 4 {
						next = here + ".word"
					}
					a.jump(opJNB, next, 0xe0+bit)
					emitShift(a, here, op, d, d, y, n, n, 1<<bit, false, false)
					a.Label(next)
				}
				a.emit(opANLI, 255&^(8*n-8))
			}
			a.jump(opJZ, here+".done")
			a.emit(opMOVDA, 0)
		} else {
			a.emit(opMOVRI, 0, count)
		}
		if a.shiftCounts != nil {
			// Estimate half the legal count range for a variable shift.
			steps := count
			if count < 0 {
				steps = 4 * n
				if unroll && !signed && (n == 2 || n == 4) {
					steps = 4
				}
			}
			a.shiftCounts[here+".shift"] = steps
		}
		a.Label(here + ".shift")
	}
	for j := range n {
		k, rotate := j, opRLC
		if right {
			k, rotate = n-1-j, opRRC
		}
		a.emit(opMOVAD, x+k)
		if j == 0 {
			if signed {
				a.emit(opMOVCBIT, 0xe7)
			} else {
				a.emit(opCLR)
			}
		}
		a.emit(rotate)
		if count != 1 || k < w {
			a.emit(opMOVDA, d+k)
		}
	}
	if count != 1 {
		a.jump(opDJNZR0, here+".shift")
	}
	if count < 0 {
		a.Label(here + ".done")
	}
}

// A nibble swap plus at most two circular rotations implements any
// byte rotation. Mask off wrapped bits for a logical shift.
func shiftMasked(a *Asm, shift int, mask byte) {
	if shift == 1 && mask == 0xfe {
		a.emit(opADD, acc)
		return
	}
	if shift == -1 && mask == 0x7f {
		a.emit(opCLR)
		a.emit(opRRC)
		return
	}
	n := shift & 7
	if n >= 3 && n <= 5 {
		a.emit(opSWAP_A)
		n = (n + 4) & 7
	}
	if n > 4 {
		for range 8 - n {
			a.emit(opRR_A)
		}
	} else {
		for range n {
			a.emit(opRL_A)
		}
	}
	if mask != 255 {
		a.emit(opANLI, int(mask))
	}
}

func (d demand) wordProduct(i ir.Inst) bool {
	n := d.need[i.Dst]
	return i.Op == ir.OpMul && (n == 2 || (n == 3 || n == 4) && d.max[i.X] <= 0xffff && d.max[i.Y] <= 0xffff)
}
