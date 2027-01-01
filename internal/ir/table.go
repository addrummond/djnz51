package ir

import (
	"encoding/binary"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/addrummond/djnz51/internal/literal"
	"github.com/addrummond/djnz51/internal/parse"
)

// Pages 0xfe and 0xff are reserved for RAM pointer tags. The final
// image (including code and vectors) must also fit the selected device.
const maxCodeObject = 0xfe00

func tableLimit(attr string) int {
	if attr == "xdata" {
		return maxObjectSize
	}
	return maxCodeObject
}

func (d declaration) pendingLayout() bool { return d.incomplete || incompleteFields(d.fields) }

// A later definition in this unit may supply an initializer or a bound.
// Remaining incomplete tentative arrays have one outer element.
func (p *frontend) completeTentatives() {
	var pending []string
	for name, d := range p.decls {
		if (d.table || d.pendingLayout()) && d.tentative && !d.defined {
			pending = append(pending, name)
		}
	}
	slices.Sort(pending)
	for _, name := range pending {
		d := p.completed(p.decls[name])
		if incompleteFields(d.fields) {
			p.errors.report(d.pos, "unknown struct tag or incomplete aggregate type")
			continue
		}
		d.incomplete = false
		d.defined = true
		if d.table {
			p.defineTable(d, nil, "")
		} else {
			p.planObject(d)
		}
		d.bindShape()
		p.decls[name] = d
	}
}

func (p *frontend) defineTable(d declaration, n *parse.Initializer, attr string) int {
	var data []byte
	if n != nil {
		data = p.tableBytes(d, n, tableLimit(attr))
	} else if d.length > 0 {
		data = make([]byte, d.length)
	} else {
		p.fail(d.pos, "incomplete static table")
		return 0
	}
	p.module.constants = append(p.module.constants, d)
	p.module.tables = append(p.module.tables, Table{d.name, data})
	return len(data)
}

func (p *frontend) tableBytes(d declaration, n *parse.Initializer, limit int) []byte {
	if value := d.characterString(n); value != nil {
		text := p.decodeString(value.Expr)
		if text.typ != Byte {
			p.fail(value.At, "incompatible string literal and array element type")
			return nil
		}
		return p.stringBytes(d, text.bytes(), limit)
	}
	data := make([]byte, d.length)
	plan := p.planInitializer(d, n)
	for _, w := range plan.writes {
		if p.failed {
			return nil
		}
		if w.kind == omittedZero {
			continue
		}
		at, k := w.at, w.index
		v, typ := uint64(w.raw), Int
		if w.kind == sourceValue {
			v, typ = p.initialConstant(plan.sources[k], w.at)
			if d.constexpr {
				v = p.exactConstant(v, typ, d.typ, false, w.at)
				typ = d.typ
			}
		}
		if typ.real() {
			p.fail(at, "expected integer constant expression")
			return nil
		}
		if d.typ == Sbyte {
			if n := signedValue(v, typ); n < -128 || n > 127 || !typ.Signed() && n < 0 {
				p.fail(at, "expected signed byte constant in -128..127")
				return nil
			}
		}
		p.recordInitializer(d.name, k, w)
		data[k] = byte(v)
	}
	return data
}

// Adjacent ordinary strings contribute a single trailing zero. An explicit
// bound equal to the character count leaves no room for the terminator.
func (p *frontend) stringBytes(d declaration, data []byte, limit int) []byte {
	if d.length == 0 {
		d.length = len(data) + 1
	}
	if len(data) > d.length || d.length > limit {
		p.fail(d.pos, "string too long for table")
		return nil
	}
	return append(data, make([]byte, d.length-len(data))...)
}

func (p *frontend) stringChunk(t token, width int) []byte {
	q := literal.Quote(t.Text)
	data, ok := literal.Encode(t.Text[q+1:len(t.Text)-1], width)
	if !ok {
		p.fail(t, "invalid escape in character constant or string")
	}
	return data
}

// Convert target code units to UTF-8 for diagnostics and assembly templates.
func (p *frontend) stringParts(parts []token) []byte {
	d := p.decodeParts(parts)
	data := d.bytes()
	switch d.typ {
	case Uint:
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(data[2*i:])
		}
		return []byte(string(utf16.Decode(units)))
	case Ulong:
		var out []byte
		for len(data) > 0 {
			out = utf8.AppendRune(out, rune(binary.LittleEndian.Uint32(data)))
			data = data[4:]
		}
		return out
	}
	return data
}
