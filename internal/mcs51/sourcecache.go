package mcs51

import (
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
)

// Give each linked instruction a stable source reference before folding
// and inlining. A single old line can split into several new ones, even
// inside an inlined helper. Zero is reserved for compiler-generated code.
func sourceRefs(p *ir.Program) (*ir.Program, []int) {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	lines := []int{0}
	for i, f := range p.Funcs {
		code := slices.Clone(f.Code)
		for j := range code {
			line := code[j].Line
			code[j].Line = len(lines)
			lines = append(lines, line)
		}
		q.Funcs[i].Code = code
	}
	q.SourceLines = lines
	return &q, lines
}

// The assembler writes a source reference in the L field. Save one
// reference per listing row alongside the exact image. On reuse, only
// rewrite that field, preserving the current bytes and inlining origins.
func (src *linkedTemplate) resolve(out *Output, lines []int) bool {
	var listing strings.Builder
	listing.Grow(len(out.Listing))
	rows := src.Rows
	record := rows == nil
	if record {
		src.Marks, src.RemovedTests = out.marks, out.removedTests
		src.SlotFolds = out.slotFolds
		src.Unreachable = out.unreachable
		src.Traces = out.traces
	}
	out.marks, out.removedTests = nil, nil
	out.slotFolds = nil
	out.unreachable = nil
	out.traces = nil
	rest := out.Listing
	for rest != "" {
		row, next, ok := strings.Cut(rest, "\n")
		if !ok {
			return false
		}
		prefix, tail, ok := strings.Cut(row, "  L")
		if !ok {
			return false
		}
		num, op, ok := strings.Cut(tail, "  ")
		if !ok {
			return false
		}
		// Optimization IDs accompany the stable source IDs only until
		// the winning image is resolved. Keep plain listings unchanged.
		if head, mark, ok := strings.Cut(num, "~"); ok && record {
			num = head
			index, e := strconv.Atoi(mark)
			if e != nil || index <= 0 || index > len(src.Marks) {
				return false
			}
			if src.RowMarks == nil {
				src.RowMarks = map[int]int{}
			}
			src.RowMarks[len(src.Rows)] = index - 1
		}
		num, more, _ := strings.Cut(num, ",")
		id, err := strconv.Atoi(num)
		if err != nil {
			return false
		}
		if record {
			for more != "" {
				var part string
				part, more, _ = strings.Cut(more, ",")
				other, e := strconv.Atoi(part)
				if e != nil || other <= 0 || other >= len(lines) {
					return false
				}
				if src.Shared == nil {
					src.Shared = make(map[int][]int)
				}
				row := len(src.Rows)
				src.Shared[row] = append(src.Shared[row], other)
			}
			if len(out.contributors) != 0 {
				row := len(src.Rows)
				for _, ref := range append([]int{id}, src.Shared[row]...) {
					for _, other := range out.contributors[ref] {
						if other != id && !slices.Contains(src.Shared[row], other) {
							if src.Shared == nil {
								src.Shared = map[int][]int{}
							}
							src.Shared[row] = append(src.Shared[row], other)
						}
					}
				}
			}
			src.Rows = append(src.Rows, id)
		} else {
			if len(rows) == 0 {
				return false
			}
			id, rows = rows[0], rows[1:]
		}
		if id < 0 || id >= len(lines) {
			return false
		}
		listing.WriteString(prefix)
		listing.WriteString("  L")
		listing.WriteString(strconv.Itoa(lines[id]))
		listing.WriteString("  ")
		listing.WriteString(op)
		listing.WriteByte('\n')
		rest = next
	}
	for row, others := range src.Shared {
		if row < 0 || row >= len(src.Rows) {
			return false
		}
		for _, id := range others {
			if id <= 0 || id >= len(lines) {
				return false
			}
		}
	}
	if len(rows) != 0 {
		return false
	}
	out.Listing = listing.String()
	return true
}

// SourceListing is a per-build sidecar. The cache retains row IDs, never
// the original comments or source text, which may change independently.
type SourceListing struct {
	Traces         []ir.LoopTrace
	Arrays         map[string]int
	Elements       map[Origin][]Element
	Literals       map[string][]byte
	Offsets        map[string]map[int]uint64
	Unreachable    []Origin
	Optimizations  map[int]*ir.Optimization
	References     map[int]Origin
	SlotFolds      []ir.SlotFold
	RemovedTests   []ir.RemovedTest
	Unused         []ir.UnusedFunction
	Sources        *cpp.Sources
	Inputs         []string
	Rows           []Origin
	Shared         map[int][]Origin
	RowHints       []string
	Definitions    map[string]Origin
	DefinitionEnds map[string]int
	Variables      map[Origin][]Variable
}

type Origin struct {
	File, Function string
	Line           int
}

// Generated C units bypass the preprocessor and need their own snapshot.
func (s *SourceListing) generated(u ir.Unit) {
	if s == nil || s.Sources == nil {
		return
	}
	if s.Sources.Files == nil {
		s.Sources.Files = make(map[string][]string)
	}
	s.Sources.Files[u.Name] = strings.Split(string(u.Source), "\n")
}

// Match sourceRefs traversal before inlining or outlining changes ownership.
func (s *SourceListing) record(p *ir.Program, src *linkedTemplate, units []ir.Unit) {
	if s == nil {
		return
	}
	if p.RuntimeSource != nil {
		s.generated(*p.RuntimeSource)
	}
	s.Literals = nil
	s.Offsets = nil
	for _, table := range p.Tables {
		if strings.HasPrefix(table.Name, "literal.") {
			if s.Literals == nil {
				s.Literals = map[string][]byte{}
				s.Offsets = p.KnownOffsets()
			}
			s.Literals[table.Name] = table.Data
		}
	}
	s.Unused = p.Unused
	s.Inputs = nil
	for _, u := range units {
		s.Inputs = append(s.Inputs, u.Name)
	}
	refs := []Origin{{}}
	hints := []string{""}
	s.Definitions = make(map[string]Origin)
	s.DefinitionEnds = make(map[string]int)
	s.Variables = map[Origin][]Variable{}
	s.Arrays = map[string]int{}
	s.Elements = map[Origin][]Element{}
	s.recordArrays(p.Objects)
	for _, f := range p.Funcs {
		s.recordArrays(f.Objects)
	}
	for _, f := range p.Funcs {
		s.recordElements(f)
		if f.DefinitionLine > 0 {
			s.DefinitionEnds[f.Name] = f.EndLine
			s.Definitions[f.Name] = Origin{f.File, f.Name, f.DefinitionLine}
		}
		for _, i := range f.Code {
			loc := Origin{f.SourceFile(i.Line), f.Name, i.Line}
			refs = append(refs, loc)
			v := sourceVariable(f, i)
			hints = append(hints, sourceHint(i.Op, v.Name))
			if v.Symbol != "" && !slices.Contains(s.Variables[loc], v) {
				s.Variables[loc] = append(s.Variables[loc], v)
			}
		}
	}
	s.Optimizations = map[int]*ir.Optimization{}
	s.References = map[int]Origin{}
	s.SlotFolds = src.SlotFolds
	for _, fold := range s.SlotFolds {
		if fold.Ref > 0 && fold.Ref < len(refs) {
			s.References[fold.Ref] = refs[fold.Ref]
		}
	}
	s.RemovedTests = src.RemovedTests
	s.Traces = src.Traces
	for _, tr := range s.Traces {
		for _, id := range tr.Guards {
			if id > 0 && id < len(refs) {
				s.References[id] = refs[id]
			}
		}
	}
	normalized := make([]*ir.Optimization, len(src.Marks))
	for row, id := range src.RowMarks {
		if id < 0 || id >= len(src.Marks) {
			continue
		}
		note := src.Marks[id]
		if note == nil || note.Header <= 0 || note.Header >= len(refs) {
			continue
		}
		if normalized[id] == nil {
			copy := *note
			copy.Symbol = sourceName(note.Symbol, nil)
			normalized[id] = &copy
		}
		s.Optimizations[row] = normalized[id]
		s.References[note.Header] = refs[note.Header]
	}
	for _, test := range src.RemovedTests {
		if test.Ref > 0 && test.Ref < len(refs) {
			s.References[test.Ref] = refs[test.Ref]
		}
	}
	s.Unreachable = nil
	for _, ref := range src.Unreachable {
		if ref > 0 && ref < len(refs) {
			s.Unreachable = append(s.Unreachable, refs[ref])
		}
	}
	ids := src.Rows
	s.Shared = make(map[int][]Origin)
	for row, others := range src.Shared {
		for _, id := range others {
			ref := refs[id]
			if ref.Line > 0 && ref != refs[ids[row]] && !slices.Contains(s.Shared[row], ref) {
				s.Shared[row] = append(s.Shared[row], ref)
			}
		}
	}
	s.Rows = make([]Origin, len(ids))
	s.RowHints = make([]string, len(ids))
	for j, id := range ids {
		// One source hint per contiguous run of a lowered operation.
		if j == 0 || ids[j-1] != id {
			s.RowHints[j] = hints[id]
		}
		s.Rows[j] = refs[id]
	}
}

// Describe the C operation represented by a run of instructions. The
// first instruction may only set up an address or initialize carry.
func sourceHint(op ir.Operation, name string) string {
	if name == "" {
		return ""
	}
	switch op {
	case ir.OpALoad, ir.OpLookup:
		return "Read from " + name + "[]"
	case ir.OpAStore:
		return "Store into " + name + "[]"
	case ir.OpLoad:
		return "Read " + name
	case ir.OpStore:
		return "Store into " + name
	case ir.OpAddr:
		return "Address of " + name
	case ir.OpParam:
		return "Parameter " + name
	}
	return ""
}

// Variable identifies a C object used at a source location. Its linked
// symbol retains scope and shadowing information for frame disambiguation.
type Variable struct {
	Symbol, Name string
	Width        int
}

func sourceVariable(f ir.Func, i ir.Inst) Variable {
	var width int
	switch i.Op {
	case ir.OpParam:
		for _, a := range f.Arguments {
			if a.Slot == int(i.Value) {
				return Variable{Name: a.Name}
			}
		}
		return Variable{}
	case ir.OpLoad, ir.OpALoad, ir.OpLookup:
		width = f.Temps[i.Dst].Width()
	case ir.OpStore, ir.OpAStore:
		width = f.Temps[i.X].Width()
	case ir.OpAddr:
		width = 1
	default:
		return Variable{}
	}
	name := sourceName(i.Name, f.Arguments)
	if name == "" {
		return Variable{}
	}
	return Variable{i.Name, name, width}
}

// Strip linkage, specialization and scope prefixes. Reject anonymous
// scratch storage instead of exposing implementation names as C variables.
func sourceName(symbol string, args []ir.Argument) string {
	name := symbol
	if strings.HasPrefix(name, "@") {
		if j := strings.LastIndexAny(name, "@$"); j > 0 {
			name = name[j:]
		}
	}
	if strings.HasPrefix(name, "$") {
		rest, ok := strings.CutSuffix(name, ".value")
		if !ok {
			return ""
		}
		n, err := strconv.Atoi(rest[strings.LastIndexByte(rest, '.')+1:])
		if err != nil || n < 0 || n >= len(args) {
			return ""
		}
		return args[n].Name
	}
	if strings.HasPrefix(name, "@") || strings.HasPrefix(name, "static.") {
		parts := strings.Split(name, ".")
		for j := 1; j < len(parts)-1; j++ {
			if _, err := strconv.Atoi(parts[j]); err == nil {
				tail := strings.Join(parts[j+1:], ".")
				if tail == "" || tail[0] >= '0' && tail[0] <= '9' {
					return ""
				}
				return tail
			}
		}
		return ""
	}
	if head, tail, ok := strings.Cut(name, "."); ok && strings.HasPrefix(head, "u") {
		if _, err := strconv.Atoi(head[1:]); err == nil {
			name = tail
		}
	}
	if strings.ContainsAny(name, "@$:") || strings.HasPrefix(name, "literal.") {
		return ""
	}
	return name
}

// Keep merged references immutable across candidate layouts. Only HTML
// builds carry these IDs through the temporary assembler listing.
type sourceID struct {
	line int
	next *sourceID
}

// A heavily shared helper can merge hundreds of sites into one line.
// Index the secondary IDs while building that list. Keep the list itself
// immutable and in exactly the same order as a sequence of small merges.
type sourceSet struct {
	dense  [1024]uint64
	sparse map[int]bool
}

func (s *sourceSet) reset(ids *sourceID) {
	clear(s.dense[:])
	clear(s.sparse)
	for x := ids; x != nil; x = x.next {
		s.add(x.line)
	}
}

// Source references usually start at one. Large or sparse line numbers
// must not force allocation proportional to the highest number.
func (s *sourceSet) add(id int) bool {
	if uint(id)>>6 < uint(len(s.dense)) {
		word := &s.dense[id>>6]
		bit := uint64(1) << (id & 63)
		if *word&bit != 0 {
			return false
		}
		*word |= bit
		return true
	}
	if s.sparse == nil {
		s.sparse = make(map[int]bool)
	}
	if s.sparse[id] {
		return false
	}
	s.sparse[id] = true
	return true
}

func (n *node) mergeSources(other node) { n.mergeIndexed(other, nil) }

func (n *node) mergeIndexed(other node, seen *sourceSet) {
	if n.mark != other.mark {
		n.mark = 0
	}
	add := func(id int) {
		if id == 0 || id == n.line {
			return
		}
		if n.line == 0 {
			n.line = id
			return
		}
		if seen != nil {
			if !seen.add(id) {
				return
			}
		} else {
			for x := n.also; x != nil; x = x.next {
				if x.line == id {
					return
				}
			}
		}
		n.also = &sourceID{id, n.also}
	}
	add(other.line)
	for x := other.also; x != nil; x = x.next {
		add(x.line)
	}
}

// Folded tails and arithmetic loops can have different local labels.
func mergeSequence(dst, src []node) {
	for _, n := range src {
		if n.kind != instructionNode {
			continue
		}
		for len(dst) > 0 && dst[0].kind != instructionNode {
			dst = dst[1:]
		}
		if len(dst) == 0 {
			return
		}
		dst[0].mergeSources(n)
		dst = dst[1:]
	}
}
