package ir

import (
	"github.com/addrummond/djnz51/internal/literal"
	"github.com/addrummond/djnz51/internal/parse"
)

// An initializer cursor walks scalar leaves. Explicit braces and designators
// select subobjects, and a compatible record expression consumes a whole subobject.
type initPart struct {
	layout       *recordLayout
	selected     bool // active alternative in the parent union
	first, end   int
	children     []initPart
	union, array bool
	characters   Type
	after        int // cursor after completing this subobject
}

func (d declaration) initializerTree() initPart {
	var leaf int
	var build func(*sourceType) initPart
	build = func(t *sourceType) initPart {
		node := initPart{first: leaf}
		switch t.kind {
		case cArray:
			node.array = true
			node.characters = t.element.characterType()
			for range t.bound {
				node.children = append(node.children, build(t.element))
			}
		case cRecord:
			l := t.record.layout().layoutInfo()
			if l == nil {
				return node
			}
			node.layout, node.union = l, l.union
			for _, m := range l.members {
				if m.padding || m.flexible {
					leaf++
					continue
				}
				node.children = append(node.children, build(m.typ))
			}
		default:
			leaf++
		}
		node.end = leaf
		return node
	}
	return build(d.sourceType().leaf().array(d.dimensions(), d.extents))
}

func (node initPart) omitted(seen []bool, zero func(int)) {
	if len(node.children) == 0 {
		if node.first < node.end && !seen[node.first] {
			zero(node.first)
		}
		return
	}
	if node.union {
		for _, child := range node.children {
			if child.selected {
				child.omitted(seen, zero)
				return
			}
		}
		node.children[0].omitted(seen, zero)
		return
	}
	for _, child := range node.children {
		child.omitted(seen, zero)
	}
}

func (node initPart) clearSelections() {
	for k := range node.children {
		node.children[k].selected = false
		node.children[k].clearSelections()
	}
}

// Follow the same promoted path as member access and offsetof. Visit each
// container so a designator selects all enclosing union alternatives.
func (node initPart) member(name string, seen []bool) (initPart, bool) {
	if node.layout == nil {
		return initPart{}, false
	}
	path := node.layout.names[name]
	for _, k := range path {
		i := node.layout.members[k].initializer
		if i < 0 {
			return initPart{}, false
		}
		node = node.child(i, seen)
	}
	return node, path != nil
}

func (node initPart) child(k int, seen []bool) initPart {
	child := node.children[k]
	// Only finishing an alternative skips the other union members.
	// Within a struct or array alternative, visit all its elements first.
	if node.union {
		// Switching alternatives discards the entire previous initializer,
		// even if a later designator switches back to that member.
		if seen != nil && !child.selected {
			clear(seen[node.first:node.end])
			node.clearSelections()
			node.children[k].selected = true
		}
		child.after = max(node.after, node.end)
	} else if k == len(node.children)-1 {
		child.after = node.after
	}
	return child
}

type writeKind uint8

const (
	omittedZero writeKind = iota
	sourceValue
	recordValue
	knownUnit
)

type initWrite struct {
	index      int
	kind       writeKind
	at         token
	raw        uint32
	terminator bool
	checked    *checkedExpr
	record     *checkedRecord
}
type initPlan struct {
	ordered bool
	writes  []initWrite
	sources map[int]*parse.Expr
	seen    []bool
	table   bool
	used    int
}

func (w initWrite) end() int {
	if w.record != nil {
		return w.index + len(w.record.object.fields)
	}
	return w.index + 1
}

func (plan *initPlan) add(w initWrite) {
	for i := w.index; i < w.end(); i++ {
		plan.seen[i] = true
	}
	plan.writes = append(plan.writes, w)
}

type stringChunk struct {
	at   token
	data []byte
}

// The character array initializer rules also apply to types compatible
// with wchar_t, char16_t and char32_t.
func (t *sourceType) characterType() Type {
	if t.kind != cScalar || t.enumeration || t.source == shortInt || t.atomic != 0 {
		return Void
	}
	switch t.scalar {
	case Byte, Sbyte:
		return Byte
	case Uint, Ulong:
		return t.scalar
	}
	return Void
}

type decodedString struct {
	typ    Type
	chunks []stringChunk
	size   int // code units, excluding the implicit terminator
}

func (p *frontend) decodeString(e *parse.Expr) decodedString {
	if d, ok := p.stringsByExpr[e]; ok {
		return d
	}
	d := p.decodeParts(e.Strings)
	if p.stringsByExpr == nil {
		p.stringsByExpr = make(map[*parse.Expr]decodedString)
	}
	p.stringsByExpr[e] = d
	return d
}

func (p *frontend) decodeParts(parts []token) decodedString {
	d := decodedString{typ: Byte}
	var prefix string
	for _, t := range parts {
		q := literal.Quote(t.Text)
		if q <= 0 {
			continue
		}
		if prefix != "" && prefix != t.Text[:q] {
			p.fail(t, "incompatible string literal prefixes")
			return d
		}
		prefix = t.Text[:q]
	}
	switch prefix {
	case "L", "u":
		d.typ = Uint
	case "U":
		d.typ = Ulong
	}
	for _, t := range parts {
		data := p.stringChunk(t, d.typ.Width())
		d.chunks = append(d.chunks, stringChunk{t, data})
		d.size += len(data) / d.typ.Width()
	}
	return d
}

// A string consumes the entire selected array, even when it contains no
// characters. Its implicit terminator occupies a slot only if it fits.
func (p *frontend) initString(target initPart, e *parse.Expr, plan *initPlan) {
	d := p.decodeString(e)
	if d.typ != target.characters {
		p.fail(e.At, "incompatible string literal and array element type")
		return
	}
	if d.size > target.end-target.first {
		p.fail(e.At, "string too long for character array")
		return
	}
	if plan.seen == nil {
		return
	}
	clear(plan.seen[target.first:target.end])
	i := target.first
	for _, chunk := range d.chunks {
		width := d.typ.Width()
		for off := 0; off < len(chunk.data); off += width {
			var b uint32
			for j := range width {
				b |= uint32(chunk.data[off+j]) << (8 * j)
			}
			plan.add(initWrite{index: i, kind: knownUnit, at: chunk.at, raw: b})
			i++
		}
	}
	if i < target.end {
		plan.add(initWrite{index: i, kind: knownUnit, terminator: true, at: e.Strings[len(e.Strings)-1]})
	}
}

// A bound-only walk and the final write plan must agree on bindings.
// Save the checked operand, not its value. Only surviving writes execute.
func (p *frontend) initOperand(e *parse.Expr, ordered bool) *checkedExpr {
	if !ordered {
		return p.checkExpression(e, 0)
	}
	if e == nil {
		return nil
	}
	x := p.checkExpression(e, 0)
	if x == nil {
		p.fail(e.At, "invalid initializer expression")
		return nil
	}
	if p.initOperands == nil {
		p.initOperands = make(map[*parse.Expr]*checkedExpr)
	}
	p.initOperands[e] = x
	return x
}

// Resolve all designators and elided braces before evaluating any leaf.
// With no seen bitmap the same walk only computes the inferred bound.
func (p *frontend) initList(node initPart, list *parse.Initializer, plan *initPlan) (used int) {
	if p.failed || list == nil {
		return 0
	}
	next := node.first
	seen := plan.seen
	for _, item := range list.Items {
		if p.failed {
			return
		}
		at, value := item.At, item.Value
		target := node
		if len(item.Path) > 0 {
			for _, part := range item.Path {
				if part.Index != nil {
					x := p.initOperand(part.Index, plan.ordered)
					if !integerConstantTree(x) {
						p.fail(at, "expected integer constant expression")
						return
					}
					idx, typ := p.constantTreeValue(x)
					idx = uint64(signedValue(idx, typ))
					if idx >= uint64(len(target.children)) || !target.array {
						p.fail(at, "array designator out of bounds")
						return
					}
					target = target.child(int(idx), seen)
				} else {
					var found bool
					target, found = target.member(part.At.Text, seen)
					if !found {
						p.fail(part.At, "unknown field %q in initializer", part.At.Text)
						return
					}
				}
			}
		} else {
			if node.union && next >= node.end {
				p.fail(at, "too many union initializer elements")
				return
			}
			for len(target.children) > 0 {
				found := false
				for k, child := range target.children {
					if child.end > next {
						target = target.child(k, seen)
						found = true
						break
					}
				}
				if !found {
					if plan.table {
						p.fail(at, "too many table entries")
					} else {
						p.fail(at, "too many initializer elements")
					}
					return
				}
				if target.first >= next && (value.List || target.layout != nil || target.characters != Void && isString(value)) {
					break
				}
			}
			if target.first < next {
				p.fail(at, "too many initializer elements")
				return
			}
		}
		if next == node.first && node.characters != Void && isString(value) {
			target = node
		}
		// With elided braces, test the record before descending to
		// its first member. The bound-only walk uses the same cursor.
		var record *checkedRecord
		if !value.List {
			checked := false
			for len(target.children) > 0 && !(target.characters != Void && isString(value)) {
				if target.layout != nil {
					if !checked {
						record = p.checkRecord(value.Expr, 0)
						checked = true
					}
					if record != nil && target.layout == record.object.layoutInfo() {
						break
					}
				}
				target = target.child(0, seen)
			}
		}
		switch {
		case target.characters != Void && isString(value):
			p.initString(target, value.Expr, plan)
		case value.List:
			if seen != nil {
				clear(seen[target.first:target.end])
				target.clearSelections()
			}
			p.initList(target, value, plan)
		case target.layout != nil && record != nil:
			if seen != nil {
				target.clearSelections()
				plan.add(initWrite{index: target.first, kind: recordValue, at: value.At, record: record})
			}
		default:
			// Designators can depend on declarations inside earlier values,
			// including values omitted by the final write plan.
			if plan.ordered {
				p.initOperand(value.Expr, true)
			}
			if seen != nil {
				if plan.sources == nil {
					plan.sources = make(map[int]*parse.Expr)
				}
				plan.sources[target.first] = value.Expr
				plan.add(initWrite{index: target.first, kind: sourceValue, at: value.At})
			}
		}
		next = max(target.end, target.after)
		used = max(used, next)
	}
	return used
}

func isString(n *parse.Initializer) bool { return n.Expr != nil && n.Expr.Kind == parse.ExprString }

// A top-level designator can jump to any row. Otherwise every row
// consumes at least one initializer, even with brace elision.
func initializerCapacity(n *parse.Initializer, limit int) int {
	for _, item := range n.Items {
		if len(item.Path) != 0 {
			return limit
		}
	}
	return min(limit, max(1, len(n.Items)))
}

// A character array accepts a single string with or without braces.
func (d declaration) characterString(init *parse.Initializer) *parse.Initializer {
	if init == nil || len(d.dims) > 1 || d.sourceType().leaf().characterType() == Void {
		return nil
	}
	if init.List && len(init.Items) == 1 && len(init.Items[0].Path) == 0 {
		init = init.Items[0].Value
	}
	if isString(init) {
		return init
	}
	return nil
}

func (p *frontend) outerLength(d declaration, inner, limit int, init *parse.Initializer) int {
	if str := d.characterString(init); str != nil {
		text := p.decodeString(str.Expr)
		size := text.size + 1
		if size > limit/d.typ.Width() {
			p.fail(str.At, "array size exceeds %d bytes", limit)
			return 0
		}
		return size
	}
	if init == nil || !init.List {
		p.fail(d.pos, "incomplete array requires an initializer")
		return 0
	}
	d.length = initializerCapacity(init, limit/d.elementSize()/inner) * inner
	if len(d.dims) > 1 {
		d.dims = append([]int(nil), d.dims...)
		d.dims[0] = d.length / inner
	}
	// Resolve self references while the outer dimension is incomplete.
	ordered := hasDefinition(init)
	if !ordered && d.pos.Identifier() {
		parse.Inspect(init, func(node parse.Node) bool {
			if e, ok := node.(*parse.Expr); ok && e.Kind == parse.ExprName && e.At.Text == d.pos.Text {
				ordered = true
			}
			return !ordered
		})
	}
	used := p.initList(d.initializerTree(), init, &initPlan{ordered: ordered})
	if used == 0 {
		p.fail(d.pos, "cannot infer empty array size")
		return 0
	}
	stride := inner * max(1, len(d.fields))
	return (used + stride - 1) / stride
}

func (d decodedString) bytes() []byte {
	if len(d.chunks) == 1 {
		return d.chunks[0].data
	}
	out := make([]byte, 0, d.size*d.typ.Width())
	for _, chunk := range d.chunks {
		out = append(out, chunk.data...)
	}
	return out
}

func (d decodedString) declaration() declaration {
	obj := declaration{typ: d.typ, length: d.size + 1}
	if d.typ == Byte {
		obj.source = plainChar
	}
	return obj
}
