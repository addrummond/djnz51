package ir

import "github.com/addrummond/djnz51/internal/parse"

// Register describes a memory-mapped peripheral. Bit addresses occupy a
// separate address space and may alias a byte register in the same header.
type Register struct {
	Address int
	Type    Type
	Bit     bool
}

// A bit base can name a visible byte register or give its address directly.
func (p *frontend) registerAddress(bit bool, args []*parse.Expr) Register {
	at := args[0].At
	var addr uint64
	if base, ok := p.module.Registers[at.Text]; bit && ok && args[0].Kind == parse.ExprName && p.decls[at.Text].defined {
		if base.Bit || base.Type != Byte {
			p.fail(at, "expected byte register")
		}
		addr = uint64(base.Address)
	} else {
		addr, _ = p.integerConstant(args[0])
	}
	if bit {
		pin, _ := p.integerConstant(args[1])
		if addr&7 != 0 || pin > 7 {
			p.fail(at, "invalid register bit")
		}
		addr += pin
	}

	if addr < 128 || addr > 255 {
		p.fail(at, "invalid register address")
	}
	return Register{Address: int(addr), Bit: bit}
}

func (p *frontend) registerDeclaration(r Register, node *parse.Declaration) {
	d := p.resolveSpec(&node.Specifiers)
	if len(node.Declarators) != 1 || len(node.Storage) != 0 || len(node.Declarators[0].Ops) != 0 || node.Declarators[0].Init != nil || node.Body != nil {
		p.fail(node.At, "expected peripheral register declaration")
		return
	}
	id := node.Declarators[0].Name
	if p.failed {
		return
	}
	if d.atomic != 0 {
		p.fail(id, "peripheral registers cannot be atomic")
		return
	}
	if !d.volatile {
		p.fail(id, "peripheral register must be volatile")
		return
	}
	scalar := d.tag == "" && d.callback == nil && !d.vaList
	if r.Bit && (!scalar || !d.boolean) {
		p.fail(id, "sbit requires bool")
		return
	}
	if !r.Bit && (!scalar || d.boolean || d.typ != Byte && d.typ != Uint) {
		p.fail(id, "sfr requires uint8_t or uint16_t")
		return
	}
	r.Type = d.typ
	if !r.valid() {
		p.fail(id, "invalid register address")
		return
	}
	if _, exists := p.decls[p.fileKey(id)]; exists {
		p.fail(id, "duplicate register declaration %q", id.Text)
		return
	}
	d.name, d.pos, d.defined = id.Text, id, true
	if prev, ok := p.linked[id.Text]; ok {
		if old, exists := p.module.Registers[id.Text]; !exists || old != r || !d.compatible(prev) {
			p.fail(id, "conflicting register declaration %q", id.Text)
			return
		}
	} else {
		if p.module.Registers == nil {
			p.module.Registers = map[string]Register{}
		}
		p.module.Registers[id.Text] = r
		p.planObject(d)
	}
	p.decls[id.Text] = d
}

func (r Register) valid() bool {
	return r.Address >= 128 && (r.Type == Byte && r.Address <= 255 || !r.Bit && r.Type == Uint && r.Address <= 254)
}
