package ir

import "github.com/addrummond/djnz51/internal/parse"

type parameterDeclaration struct {
	group *parse.Declaration
	item  *parse.Declarator
	index int
}

// C11 6.9.1. The identifier list determines argument order. Each
// declaration can supply several of those parameters in any order.
func (p *frontend) identifierDeclarations(op *parse.Operator) []parameterDeclaration {
	positions := map[string]int{}
	var ordered []parameterDeclaration
	for k, id := range op.Identifiers {
		if _, exists := positions[id.Text]; exists {
			p.fail(id, "duplicate parameter %q", id.Text)
			return nil
		}
		positions[id.Text] = k
	}
	for _, group := range op.Params {
		if len(group.Declarators) == 0 {
			p.fail(group.At, "expected parameter declaration")
			return nil
		}
		for _, item := range group.Declarators {
			idx, ok := positions[item.Name.Text]
			if !ok || item.Init != nil {
				p.fail(item.Name, "invalid parameter declaration for %q", item.Name.Text)
				return nil
			}
			ordered = append(ordered, parameterDeclaration{group, item.Declarator, idx})
			delete(positions, item.Name.Text)
		}
	}
	for _, id := range op.Identifiers {
		if _, missing := positions[id.Text]; missing {
			p.fail(id, "missing declaration for parameter %q", id.Text)
			return nil
		}
	}
	return ordered
}

func promoteIdentifierParameters(fn *declaration) {
	// Callers and compatible prototypes use the promoted type. The
	// function body observes a separate object of the declared type.
	for k, typ := range fn.params {
		arg := fn.formalType(k)
		if arg.ctype.kind != cScalar {
			continue
		}
		switch {
		case typ.IsByte():
			typ = Int
		case typ == Float || typ == Float24:
			typ = Double
		case arg.source != shortInt:
			continue
		}
		local := arg.lvalue
		arg.declared = &local
		arg.ctype = &sourceType{scalar: typ}
		arg.typ, arg.source, arg.boolean = typ, 0, false
		fn.params[k] = typ
	}
}
