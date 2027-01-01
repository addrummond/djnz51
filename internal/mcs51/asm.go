// Package mcs51 assembles a focused subset of the classic 8051 instruction set.
package mcs51

import (
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/ir"
)

// CaseFirstNote explains the switch entry jump in both listing formats.
const CaseFirstNote = "Jump to dispatch (case-first switch layout)"

// DoubleANote describes adding a register known to equal A.
const DoubleANote = "Double A, shifting bit 7 into carry"

// CarryMaskNote describes both direct and register encodings of A - A - C.
const CarryMaskNote = "A minus itself minus carry gives 0 or 0xFF"

const CarryLoadNote = "Add incoming carry to the source byte using the cleared accumulator"
const BorrowTestNote = "Subtract from zero to set carry if the byte or incoming carry is nonzero"

type nodeKind uint8

const (
	instructionNode nodeKind = iota
	labelNode
	orgNode
)

// Only the transfer form changes when a page search moves an instruction.
type branchForm struct {
	via                    int8 // Relative displacement to a jump to the same destination.
	longBranch, pageBranch bool
}

type node struct {
	extra     *nodeExtra
	kind      nodeKind
	marker    bool   // Untargeted IR position during register optimization.
	symbol    uint16 // One-based label ID in a packed page search.
	ordinal   uint32 // Pass-local symbol ID, then input position during page search.
	args      []int
	label     string
	line      int
	also      *sourceID
	origin    *string
	op        opcode
	localCode bool   // Keep this statement out of shared helpers and tails.
	hotReg    bool   // Prioritize promotion inside the selected statement.
	callLive  byte   // Additional registers live at this call or return.
	mark      uint32 // One-based optimization ID in the listing sidecar.

	caseFirst bool
	carryLoad bool
	shiftMask byte // Nonzero for synthesized doubling and carry masks.
	caseTest  bool // Candidate case or default edge for dense dispatch.
	bitTest   bool // Selected MOV C,bit whose carry is used only by the following branch.
	branchForm
	org int

	pageEntry          bool   // A packed function label with a matching @end marker.
	preservesRegisters bool   // Call restores bank registers, ACC and carry on return.
	pageMarkers        uint32 // Unreferenced labels packed with a variable-width instruction.
}

// Keep uncommon assembler payloads out of every instruction and label.
// Each payload is immutable after emission and survives copies of the node.
type nodeExtra struct {
	inline *inlineCode
	fixup  *codeFixup
	trap   string
}

func (n *node) inline() *inlineCode {
	if n.extra == nil {
		return nil
	}
	return n.extra.inline
}

func (n *node) fixup() *codeFixup {
	if n.extra == nil {
		return nil
	}
	return n.extra.fixup
}

func (n *node) trap() string {
	if n.extra == nil {
		return ""
	}
	return n.extra.trap
}

// Asm is a small, zero-value-ready 8051 assembler.
type Asm struct {
	owner           *assemblyBuffers
	foregroundBanks int // PSW select bits that can be live at interrupt entry.

	tableStarts   map[string]int // First DB node in each CODE table with pointer initializers.
	marks         []*ir.Optimization
	mark          uint32
	skipPeephole  bool // Differential probes only.
	refs          *registerLabels
	forwardedAdds byteSet        // Immediates introduced by register forwarding.
	sb1           bool           // MOVX @Ri addresses unpaged XRAM.
	extended      bool           // XDATA spans multiple pages.
	far           bool           // Three-byte object pointers.
	shiftCounts   map[string]int // Loop counts before helper extraction moves the setup instructions.
	nodes         []node
	spare         []node
	currentLine   int
	multi         bool
	origin        *string
}

// Only a completed emission can release its two alternating arrays.
// Neither the linked output nor the retained scheduling plan owns nodes.
// Keep small helper streams from displacing full program buffers.
var nodeBuffers [8]sync.Pool

const maxPooledNodes = 512 << (len(nodeBuffers) - 1)

func nodeClass(n int) int { return bits.Len(uint(max(n, 1)-1) >> 9) }

func (p *assemblyBuffers) nodesFor(n int) []node {
	if k := nodeClass(n); k < len(nodeBuffers) {
		if p != nil {
			if b := reuseBuffer(p, &p.nodes[k]); b != nil {
				return b
			}
		} else if b, _ := nodeBuffers[k].Get().([]node); cap(b) >= n {
			return b[:0]
		}
		n = 512 << k
	}
	return make([]node, 0, n)
}

// Sharing and linking rewrite nodes but leave their operands immutable.
func (a *Asm) copyStream() *Asm {
	b := *a
	b.nodes = append(a.takeBuffer(len(a.nodes)), a.nodes...)
	b.spare = nil
	return &b
}

func (a *Asm) releaseNodes() {
	for _, buf := range [][]node{a.nodes, a.spare} {
		if cap(buf) > 0 && cap(buf) <= maxPooledNodes {
			clear(buf[:cap(buf)])
			if k := nodeClass(cap(buf)); cap(buf) == 512<<k {
				if a.owner != nil {
					retainBuffer(a.owner, &a.owner.nodes[k], buf[:0], nodeBytes*cap(buf))
				} else {
					nodeBuffers[k].Put(buf[:0])
				}
			}
		}
	}
	a.nodes, a.spare = nil, nil
}

// Rewrites that need the original sequence for lookahead alternate
// between two buffers. Taking the spare transfers ownership to the
// caller, including when it constructs a separate candidate.
func (a *Asm) takeBuffer(n int) []node {
	buf := a.spare
	a.spare = nil
	if cap(buf) < n {
		return a.owner.nodesFor(n)
	}
	return buf[:0]
}

func (a *Asm) replaceNodes(nodes []node) {
	a.nodes, a.spare = nodes, a.nodes
}

// Org sets the address for subsequent output.
func (a *Asm) Org(addr int) {
	a.nodes = append(a.nodes, node{kind: orgNode, org: addr, line: a.currentLine})
}

// Label defines a code label.
func (a *Asm) Label(name string) {
	a.nodes = append(a.nodes, node{kind: labelNode, label: name, line: a.currentLine})
}

func (a *Asm) sourceLabel(name string) { a.Label(name); a.nodes[len(a.nodes)-1].marker = true }

// Emit appends an instruction. Arguments are byte values, except for CJNE,
// whose arguments are the compared immediate and a relative byte displacement.
func (a *Asm) Emit(op string, args ...int) { a.Jump(op, "", args...) }

// Jump appends a branch to a label. The textual assembler interface
// accepts case-insensitive mnemonics. Compiler emitters use typed forms.
func (a *Asm) Jump(op, label string, args ...int) {
	name := strings.ToUpper(op)
	id := opcodeByName[name]
	if id == opNone {
		// Invalid instructions have no destination. Keep the spelling for
		// the layout diagnostic without enlarging every instruction.
		label = name
	}
	a.jump(id, label, args...)
}

// Single-byte operands (especially table data) share immutable storage.
// Any rewrite that changes an operand must replace or clone its slice.
var byteOperands = func() (values [256]int) {
	for i := range values {
		values[i] = i
	}
	return
}()

// Register and byte pairs cover common moves in both directions.
// Limit the shared table to the eight register numbers on one side.
var registerOperands = func() (pairs [8][256][2][2]int) {
	for r := range pairs {
		for v := range pairs[r] {
			pairs[r][v] = [2][2]int{{r, v}, {v, r}}
		}
	}
	return
}()

func byteOperand(v int) []int {
	if uint(v) < 256 {
		return byteOperands[v : v+1 : v+1]
	}
	return []int{v}
}

func (a *Asm) emit(op opcode, args ...int) { a.jump(op, "", args...) }
func (a *Asm) jump(op opcode, label string, args ...int) {
	var operands []int
	if len(args) == 1 {
		operands = byteOperand(args[0])
	} else if len(args) == 2 && uint(args[0]) < 8 && uint(args[1]) < 256 {
		operands = registerOperands[args[0]][args[1]][0][:]
	} else if len(args) == 2 && uint(args[1]) < 8 && uint(args[0]) < 256 {
		operands = registerOperands[args[1]][args[0]][1][:]
	} else if len(args) > 1 {
		operands = append([]int(nil), args...)
	}
	a.nodes = append(a.nodes, node{kind: instructionNode, mark: a.mark, origin: a.origin, op: op, args: operands, label: label, line: a.currentLine})
}

// Line sets the source line recorded by subsequent instructions and labels.
func (a *Asm) Line(n int) {
	a.mark = 0
	a.currentLine = n
	a.origin = nil
}

func instrSize(n node) int { return n.width() }

// Register promotion leaves direct aliases of R0..R7 in DJNZ nodes.
// Select the short form after allocation, including during branch layout.
func (n *node) registerDJNZ() bool {
	return n.op == opDJNZ && len(n.args) == 1 && uint(n.args[0]) < 8
}

func (n *node) width() int {
	return n.branchForm.width(n.op, n.shortWidth())
}

func (n *node) shortWidth() int {
	if n.op == pageSpan {
		return n.org
	}
	if code := n.inline(); code != nil {
		return len(code.data)
	}
	size := int(instructions[n.op].width)
	if n.registerDJNZ() {
		size--
	}
	return size
}

func (n branchForm) width(op opcode, size int) int {
	if !n.longBranch && !n.pageBranch {
		return size
	}
	switch op {
	case opSJMP, opJZ, opJNZ, opJC, opJNC, opJB, opJNB:
		if n.pageBranch {
			return size + 2
		}
		return size + 3
	case opJMP, opCALL:
		if n.longBranch {
			return 3
		}
	case opDJNZ, opCJNEA, opCJNER, opJBC:
		if n.longBranch {
			return size + 5
		}
	}
	return size
}

// Local analysis passes share scratch storage across inlining trials.
// A map returned to the caller as part of a linked image must stay private.
var labelPool = sync.Pool{New: func() any { return make(map[string]int) }}

func borrowLabels() map[string]int { return labelPool.Get().(map[string]int) }
func releaseLabels(m map[string]int) {
	clear(m)
	labelPool.Put(m)
}

func (a *Asm) layout() (map[string]int, []int, error) {
	labels := make(map[string]int)
	pcs := make([]int, len(a.nodes))
	if _, err := a.layoutInto(labels, pcs, nil); err != nil {
		return nil, nil, err
	}
	return labels, pcs, nil
}

type codeOverflow int

func (e codeOverflow) Error() string {
	return fmt.Sprintf("line %d: code exceeds 8051 address space", int(e))
}

func (a *Asm) layoutInto(labels map[string]int, addresses []int, plan *relaxPlan) (int, error) {
	pc, total := 0, 0
	for i := range a.nodes {
		n := &a.nodes[i]
		switch n.kind {
		case orgNode:
			if plan != nil {
				plan.widths[i] = ^n.org
			}
			if n.org < 0 || n.org > 0xFFFF {
				return 0, fmt.Errorf("line %d: origin 0x%X outside 8051 code space", n.line, n.org)
			}
			pc = n.org
		case labelNode:
			if pc > 0xffff {
				return 0, fmt.Errorf("line %d: label %q exceeds 8051 code space", n.line, n.label)
			}
			addresses[i] = pc
			if plan != nil && plan.positions != nil {
				plan.positions[n.symbol] = i
				plan.widths[i] = 0
				continue
			}
			if labels == nil {
				continue
			}
			if n.label == "" {
				return 0, fmt.Errorf("line %d: empty label", n.line)
			}
			if _, exists := labels[n.label]; exists {
				return 0, fmt.Errorf("line %d: duplicate label %q", n.line, n.label)
			}
			if plan != nil {
				labels[n.label] = i
				plan.widths[i] = 0
			} else {
				labels[n.label] = pc
			}
		case instructionNode:
			size := n.width()
			if plan != nil {
				plan.widths[i] = size
				if n.label != "" {
					plan.branches = append(plan.branches, branchEdge{from: i})
				}
			}
			if size == 0 && n.inline() == nil {
				return 0, fmt.Errorf("line %d: unsupported instruction %q", n.line, n.label)
			}
			addresses[i] = pc
			pc += size
			total += size
			if pc > 0x10000 {
				return 0, codeOverflow(n.line)
			}
		}
	}
	return total, nil
}

// Build encodes the program into a sparse image, returns symbol addresses, and
// produces a listing containing address, bytes, source line, and instruction.
func (a *Asm) Build() (ihex.Image, map[string]int, string, error) {
	return a.buildBelow(0)
}

func (a *Asm) buildBelow(limit int) (ihex.Image, map[string]int, string, error) {
	return a.buildSized(limit, len(a.nodes)/4)
}

func (a *Asm) buildSized(limit, labelCount int) (ihex.Image, map[string]int, string, error) {
	plan := relaxPlans.Get().(*relaxPlan)
	defer relaxPlans.Put(plan)
	labels, addresses, err := a.relaxInto(make(map[string]int, labelCount), resizeScratch(&plan.pcs, len(a.nodes)), limit, plan)
	if err != nil {
		return nil, nil, "", err
	}
	return a.encode(labels, addresses)
}

func (a *Asm) relax(limit int) (map[string]int, []int, error) {
	plan := relaxPlans.Get().(*relaxPlan)
	defer relaxPlans.Put(plan)
	return a.relaxWith(plan, limit)
}

func (a *Asm) relaxWith(plan *relaxPlan, limit int) (map[string]int, []int, error) {
	return a.relaxInto(make(map[string]int, len(a.nodes)/2), make([]int, len(a.nodes)), limit, plan)
}

var errNoGain = fmt.Errorf("order cannot improve occupied size")

// Relaxation changes only branch widths. Keep the rest of the layout
// in a dense stream to avoid decoding every instruction on every sweep.
type relaxPlan struct {
	pcs       []int // Private through encoding when no caller retains the PC array.
	widths    []int // negative values encode an origin as ^address
	branches  []branchEdge
	positions []int // Packed symbol ID to index in this permutation.
}

type branchEdge struct{ from, to int }

var relaxPlans = sync.Pool{New: func() any { return new(relaxPlan) }}

func (p *relaxPlan) update(a *Asm, steps []pageStep, addresses []int, first int) error {
	pc := addresses[first]
	for i := first; i < len(p.widths); i++ {
		width := p.widths[i]
		if width < 0 {
			pc = ^width
			continue
		}
		addresses[i] = pc
		pc += width
		if pc >= 0x10000 {
			if steps != nil {
				if pc > 0x10000 || steps[i].kind == labelNode {
					return codeOverflow(0)
				}
				continue
			}
			// Retain the assembler's exact boundary and label diagnostics.
			_, err := a.layoutInto(nil, addresses, nil)
			return err
		}
	}
	return nil
}

// Widths only increase during relaxation. A strict bound is safe for
// challengers, but even a losing seed can generate a better permutation.
func (a *Asm) relaxInto(labels map[string]int, addresses []int, limit int, plan *relaxPlan) (map[string]int, []int, error) {
	// Labels and their definitions stay fixed throughout relaxation.
	// Only their addresses and the branch forms can change.
	clear(labels)
	resizeScratch(&plan.widths, len(a.nodes))
	plan.branches = plan.branches[:0]
	total, err := a.layoutInto(labels, addresses, plan)
	if err != nil {
		return nil, nil, err
	}
	if err := plan.relax(a, nil, labels, addresses, total, limit); err != nil {
		return nil, nil, err
	}
	// Publish addresses only once, after every branch width is fixed.
	if plan.positions == nil {
		for name, j := range labels {
			labels[name] = addresses[j]
		}
	}
	return labels, addresses, nil
}

// Ordinary assembly and compact page permutations use the same widening
// rules. A detour can change even if the branch itself keeps its width.
func (plan *relaxPlan) relax(a *Asm, steps []pageStep, labels map[string]int, addresses []int, total, limit int) error {
	dirty := 0
	for iteration := 0; iteration <= 2*len(plan.widths); iteration++ {
		if limit != 0 && total >= limit {
			return errNoGain
		}
		first := len(plan.widths)
		widen := func(i, width int) {
			total += width - plan.widths[i]
			plan.widths[i] = width
			first = min(first, i)
		}
		for j, edge := range plan.branches {
			i, index := edge.from, edge.to
			var op opcode
			var n *branchForm
			if steps != nil {
				v := &steps[i]
				op, n = v.op, &v.branchForm
				if iteration == 0 {
					index = plan.positions[v.symbol]
					plan.branches[j].to = index
				}
			} else {
				v := &a.nodes[i]
				op, n = v.op, &v.branchForm
				if iteration == 0 {
					if plan.positions != nil {
						index = plan.positions[v.symbol]
					} else {
						var ok bool
						index, ok = labels[v.label]
						if !ok {
							return fmt.Errorf("line %d: undefined label %q", v.line, v.label)
						}
					}
					plan.branches[j].to = index
				}
			}
			// Both endpoints retain their addresses. A detour also depends
			// on a third instruction that can move independently.
			if iteration != 0 && i < dirty && index < dirty && n.via == 0 {
				continue
			}
			if n.longBranch {
				continue
			}
			target := addresses[index]
			after := addresses[i] + 2
			switch op {
			case opDJNZ, opCJNEA, opCJNER, opJBC:
				n.via = 0
				if !relativeFits(addresses[i]+plan.widths[i], target) {
					if delta := a.nearJump(i, addresses, steps, plan.widths[i]); delta != 0 {
						n.via = delta
						continue
					}
					n.longBranch = true
					widen(i, plan.widths[i]+5)
				}
				continue
			case opCALL:
			case opJMP, opJZ, opJNZ, opJC, opJNC, opJB, opJNB:
				if op == opJB || op == opJNB {
					after++
				}
				if !n.pageBranch && relativeFits(after, target) {
					continue
				}
				if op != opJMP {
					after += 2
				}
			default:
				continue
			}
			// AJMP and ACALL take their high five bits from the PC after
			// the instruction. Recheck after every expansion near a page edge.
			if after>>11 != target>>11 {
				n.longBranch = true
				n.pageBranch = false
				widen(i, n.width(op, int(instructions[op].width)))
			} else if !n.pageBranch {
				n.pageBranch = true
				// ACALL and AJMP replace two-byte placeholders. A
				// conditional branch needs a separate AJMP after it.
				if op != opCALL && op != opJMP {
					widen(i, n.width(op, int(instructions[op].width)))
				}
			}
		}
		if first < len(plan.widths) {
			dirty = first
			if err := plan.update(a, steps, addresses, first); err != nil {
				return err
			}
			continue
		}
		return nil
	}
	return fmt.Errorf("branch layout did not converge")
}

// Recheck the detour on every layout iteration because other branches
// can grow or move. The original label remains the semantic destination.
func (a *Asm) nearJump(i int, pcs []int, steps []pageStep, width int) int8 {
	after := pcs[i] + width
	for _, step := range []int{1, -1} {
		for j := i + step; j >= 0 && j < len(pcs); j += step {
			if steps != nil {
				n := &steps[j]
				if n.kind == orgNode || !relativeFits(after, pcs[j]) {
					break
				}
				if n.op == opJMP && n.symbol == steps[i].symbol && pcs[j] != after {
					return int8(pcs[j] - after)
				}
				continue
			}
			n := a.nodes[j]
			if n.kind == orgNode || !relativeFits(after, pcs[j]) {
				break
			}
			if n.op == opJMP && n.label == a.nodes[i].label && pcs[j] != after {
				return int8(pcs[j] - after)
			}
		}
	}
	return 0
}

func relativeFits(from, target int) bool {
	delta := target - from
	return delta >= -128 && delta <= 127
}

func (a *Asm) encode(labels map[string]int, addresses []int) (ihex.Image, map[string]int, string, error) {
	image := make(ihex.Image, min(len(a.nodes), 65536))
	listing := strings.Builder{}
	listing.Grow(len(a.nodes) * 24)
	for i, n := range a.nodes {
		if n.kind != instructionNode {
			continue
		}
		addr := addresses[i]
		if r := n.fixup(); r != nil {
			base, ok := labels[r.base]
			if !ok {
				return nil, nil, "", fmt.Errorf("unresolved CODE initializer %s", r.base)
			}
			n.args = []int{(base + r.addend) >> r.shift & 255}
		}
		var buf instructionBuffer
		data, err := buf.encode(n, addr, labels)
		if err != nil {
			return nil, nil, "", err
		}
		for offset, b := range data {
			at := addr + offset
			if at > 0xFFFF {
				return nil, nil, "", fmt.Errorf("line %d: instruction exceeds 8051 code space", n.line)
			}
			if _, exists := image[uint32(at)]; exists {
				return nil, nil, "", fmt.Errorf("line %d: instruction overlaps address 0x%04X", n.line, at)
			}
			image[uint32(at)] = b
		}
		if code := n.inline(); code != nil {
			start := 0
			for _, end := range code.ends {
				writeRow(&listing, n, addr+start, data[start:end])
				start = end
			}
		} else {
			writeRow(&listing, n, addr, data)
		}
	}
	return image, labels, listing.String(), nil
}

func writeRow(listing *strings.Builder, n node, addr int, data []byte) {
	// Every trial image has a listing. Write the fixed-width fields
	// directly and reuse the decimal conversion buffer for all operands.
	const digits = "0123456789ABCDEF"
	hexByte := func(v byte) {
		listing.WriteByte(digits[v>>4])
		listing.WriteByte(digits[v&15])
	}
	var buf [24]byte
	number := func(n int) { listing.Write(strconv.AppendInt(buf[:0], int64(n), 10)) }
	hexByte(byte(addr >> 8))
	hexByte(byte(addr))
	listing.WriteString("  ")
	for _, b := range data {
		hexByte(b)
		listing.WriteByte(' ')
	}
	listingOp := n.op.String()
	if n.inline() != nil {
		listingOp = "INLINE " + asm51.Format(data, addr)
	}
	if n.op == opCJNEA || n.op == opCJNER {
		listingOp = "CJNE"
	}
	if n.op == opCALL {
		listingOp = "ACALL"
		if n.longBranch {
			listingOp = "LCALL"
		}
	}
	if n.op == opJMP {
		if n.pageBranch {
			listingOp = "AJMP"
		} else if n.longBranch {
			listingOp = "LJMP"
		} else {
			listingOp = "SJMP"
		}
	}
	listing.WriteString(" L")
	number(n.line)
	for id := n.also; id != nil; id = id.next {
		listing.WriteByte(',')
		number(id.line)
	}
	if n.mark != 0 {
		listing.WriteByte('~')
		number(int(n.mark))
	}
	listing.WriteString("  ")
	listing.WriteString(listingOp)
	if n.label != "" {
		listing.WriteByte(' ')
		listing.WriteString(n.label)
	}
	if len(n.args) > 0 && (n.label == "" || n.op == opCJNEA || n.op == opCJNER || n.op == opDJNZ || n.op == opJBC || n.op == opJB || n.op == opJNB) {
		listing.WriteString(" [")
		for j, arg := range n.args {
			if j > 0 {
				listing.WriteByte(' ')
			}
			number(arg)
		}
		listing.WriteByte(']')
	}
	if n.origin != nil {
		fmt.Fprintf(listing, "  ; inlined from %q", *n.origin)
	}
	if trap := n.trap(); trap == ir.HaltTrap {
		listing.WriteString("  ; " + trap)
	} else if trap != "" {
		listing.WriteString("  ; Trap: " + trap)
	}
	if n.carryLoad {
		switch n.op {
		case opSUBB, opSUBBR:
			listing.WriteString("  ; " + BorrowTestNote)
		case opADDC, opADDCR:
			listing.WriteString("  ; " + CarryLoadNote)
		}
	}
	if n.shiftMask != 0 {
		switch n.op {
		case opADDR:
			listing.WriteString("  ; " + DoubleANote)
		case opRL_A, opRR_A, opSWAP_A:
			fmt.Fprintf(listing, "  ; Shift carry into bit %d to get 0 or 0x%02X", bits.TrailingZeros8(n.shiftMask), n.shiftMask)
		case opSUBB, opSUBBR:
			listing.WriteString("  ; " + CarryMaskNote)
		}
	}
	if n.op == opJMP && n.caseFirst {
		listing.WriteString("  ; " + CaseFirstNote)
	}
	listing.WriteByte('\n')
}

// An expanded three-byte conditional, its skip and a long jump
// occupy at most eight bytes. Inline assembly owns its byte stream.
// The returned slice is valid until this buffer is reused.
type instructionBuffer [8]byte

func encodeInstruction(n node, addr int, labels map[string]int) ([]byte, error) {
	var buf instructionBuffer
	return buf.encode(n, addr, labels)
}

func (buf *instructionBuffer) encode(n node, addr int, labels map[string]int) ([]byte, error) {
	target, ok := labels[n.label]
	return buf.encodeTarget(n, addr, target, ok)
}

func (buf *instructionBuffer) encodeTarget(n node, addr, target int, hasTarget bool) ([]byte, error) {
	if code := n.inline(); code != nil {
		return code.data, nil
	}
	badArgs := func(want string) ([]byte, error) {
		return nil, fmt.Errorf("line %d: %s expects %s", n.line, n.op, want)
	}
	byteArg := func(index int) (byte, bool) {
		if index >= len(n.args) || n.args[index] < 0 || n.args[index] > 255 {
			return 0, false
		}
		return byte(n.args[index]), true
	}

	switch n.op {
	case opLJMP, opLCALL, opCALL:
		if !hasTarget || len(n.args) != 0 {
			return badArgs("one label")
		}
		op := byte(0x02)
		if n.op == opCALL && n.pageBranch {
			return append(buf[:0], 0x11|byte(target>>3)&0xe0, byte(target)), nil
		}
		if n.op == opLCALL || n.op == opCALL {
			op = 0x12
		}
		return append(buf[:0], op, byte(target>>8), byte(target)), nil
	case opJMP, opSJMP:
		if !hasTarget || len(n.args) != 0 {
			return badArgs("one label")
		}
		if n.pageBranch {
			return append(buf[:0], 0x01|byte(target>>3)&0xe0, byte(target)), nil
		}
		if n.longBranch {
			return append(buf[:0], 0x02, byte(target>>8), byte(target)), nil
		}
		delta := target - (addr + 2)
		if delta < -128 || delta > 127 {
			return nil, fmt.Errorf("line %d: SJMP target %q is out of range (%d)", n.line, n.label, delta)
		}
		return append(buf[:0], 0x80, byte(int8(delta))), nil
	case opJZ, opJNZ, opJC, opJNC, opJB, opJNB:
		b := append(buf[:0], instructions[n.op].bits)
		if n.op == opJB || n.op == opJNB {
			bit, ok := byteArg(0)
			if !hasTarget || len(n.args) != 1 || !ok {
				return badArgs("bit address and a label")
			}
			b = append(b, bit)
		} else if !hasTarget || len(n.args) != 0 {
			return badArgs("one label")
		}
		if n.pageBranch {
			b[0] ^= 0x10
			return append(b, 2, 0x01|byte(target>>3)&0xe0, byte(target)), nil
		}
		if n.longBranch {
			b[0] ^= 0x10
			return append(b, 3, 0x02, byte(target>>8), byte(target)), nil
		}
		after := addr + len(b) + 1
		if !relativeFits(after, target) {
			return nil, fmt.Errorf("line %d: %s target %q is out of range", n.line, n.op, n.label)
		}
		return append(b, byte(int8(target-after))), nil
	case opCJNE:
		if n.label != "" {
			if len(n.args) != 1 {
				return badArgs("immediate argument and a label")
			}
			imm, ok := byteArg(0)
			if !ok {
				return badArgs("an immediate byte in 0..255")
			}
			if !hasTarget {
				return nil, fmt.Errorf("line %d: undefined label %q", n.line, n.label)
			}
			delta := target - (addr + 3)
			if delta < -128 || delta > 127 {
				return nil, fmt.Errorf("line %d: CJNE target %q is out of range (%d)", n.line, n.label, delta)
			}
			return append(buf[:0], 0xB4, imm, byte(int8(delta))), nil
		}
		if len(n.args) != 2 || n.args[0] < 0 || n.args[0] > 255 || n.args[1] < -128 || n.args[1] > 127 {
			return badArgs("(A,#imm,rel) with immediate byte and displacement in -128..127")
		}
		return append(buf[:0], 0xB4, byte(n.args[0]), byte(int8(n.args[1]))), nil
	case opDJNZ, opCJNEA, opCJNER, opJBC:
		op := byte(0xd5)
		operand, ok := byteArg(0)
		if n.op == opCJNER {
			if !ok || operand > 7 || len(n.args) != 2 {
				return badArgs("register, immediate and label")
			}
			op = 0xb8 + operand
			operand, ok = byteArg(1)
		} else if len(n.args) != 1 {
			return badArgs("one byte and label")
		}
		if !hasTarget || !ok {
			return badArgs("byte operand and label")
		}
		if n.op == opJBC {
			op = 0x10
		}
		if n.op == opCJNEA {
			op = 0xb4
		}
		prefix := append(buf[:0], op, operand)
		if n.registerDJNZ() {
			prefix = append(buf[:0], 0xd8+operand)
		}
		// These branches have no inverse. Skip the long jump on fallthrough.
		if n.longBranch {
			return append(prefix, 2, 0x80, 3, 2, byte(target>>8), byte(target)), nil
		}
		if n.via != 0 {
			return append(prefix, byte(n.via)), nil
		}
		after := addr + len(prefix) + 1
		if !relativeFits(after, target) {
			return nil, fmt.Errorf("line %d: %s out of range", n.line, n.op)
		}
		return append(prefix, byte(target-after)), nil
	case opDJNZR0:
		if !hasTarget || len(n.args) != 0 {
			return badArgs("one label")
		}
		delta := target - (addr + 2)
		if delta < -128 || delta > 127 {
			return nil, fmt.Errorf("line %d: DJNZR0 target %q is out of range (%d)", n.line, n.label, delta)
		}
		return append(buf[:0], 0xD8, byte(int8(delta))), nil
	case opRET:
		if len(n.args) != 0 || n.label != "" {
			return badArgs("no operands")
		}
		return append(buf[:0], 0x22), nil
	case opCLR:
		if len(n.args) != 0 || n.label != "" {
			return badArgs("no operands (carry)")
		}
		return append(buf[:0], 0xC3), nil
	case opCLR_A:
		if len(n.args) != 0 || n.label != "" {
			return badArgs("no operands")
		}
		return append(buf[:0], 0xE4), nil
	case opMOVAtR0A:
		if len(n.args) != 0 || n.label != "" {
			return badArgs("no operands")
		}
		return append(buf[:0], 0xF6), nil
	case opDEC, opINC:
		if len(n.args) != 1 || n.args[0] < 0 || n.args[0] > 255 || n.label != "" {
			return badArgs("one direct byte address")
		}
		op := byte(0x05)
		if n.op == opDEC {
			op = 0x15
		}
		return append(buf[:0], op, byte(n.args[0])), nil
	case opMOVRI:
		if len(n.args) != 2 || n.args[0] < 0 || n.args[0] > 7 || n.args[1] < 0 || n.args[1] > 255 || n.label != "" {
			return badArgs("register 0..7 and immediate byte")
		}
		return append(buf[:0], byte(0x78+n.args[0]), byte(n.args[1])), nil
	case opMOVDI, opMOVDD, opANLDI, opORLDI, opXRLDI:
		if len(n.args) != 2 || n.label != "" {
			return badArgs("two byte operands")
		}
		x, okX := byteArg(0)
		y, okY := byteArg(1)
		if !okX || !okY {
			return badArgs("two operands in 0..255")
		}
		if n.op != opMOVDD {
			op := instructions[n.op].bits
			return append(buf[:0], op, x, y), nil
		}
		return append(buf[:0], 0x85, y, x), nil
	case opMOVAD, opMOVDA, opMOVAI, opXRLI:
		if len(n.args) != 1 || n.label != "" {
			return badArgs("one byte operand")
		}
		x, ok := byteArg(0)
		if !ok {
			return badArgs("one operand in 0..255")
		}
		switch n.op {
		case opMOVAD:
			return append(buf[:0], 0xE5, x), nil
		case opMOVDA:
			return append(buf[:0], 0xF5, x), nil
		case opMOVAI:
			return append(buf[:0], 0x74, x), nil
		case opXRLI:
			return append(buf[:0], 0x64, x), nil
		}
	case opADD, opADDC, opSUBB, opORL, opXRL:
		if len(n.args) != 1 || n.args[0] < 0 || n.args[0] > 255 || n.label != "" {
			return badArgs("(A,direct) with direct byte address")
		}
		op := instructions[n.op].bits
		return append(buf[:0], op, byte(n.args[0])), nil
	}
	return buf.extraEncoding(n, target, hasTarget)
}

// SortedSymbols returns symbol names in address order for stable presentation.
func SortedSymbols(symbols map[string]int) []string {
	names := make([]string, 0, len(symbols))
	for name := range symbols {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if symbols[names[i]] == symbols[names[j]] {
			return names[i] < names[j]
		}
		return symbols[names[i]] < symbols[names[j]]
	})
	return names
}
