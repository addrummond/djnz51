package ir

import (
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

type switchCase struct {
	value  uint64
	target int
	at     token
}
type switchTargets struct {
	typ      Type
	cases    []switchCase
	fallback int
}
type caseScope struct {
	active     []string
	typ        Type
	caseLines  map[uint64]int
	hasDefault bool
}

// Labels can occur inside another statement, including a nested loop.
// At block scope C23 also permits a label before a declaration or closing brace.
func (p *bodyChecker) caseLabel(n *parse.Stmt, out *checkedStatement) {
	at := n.At
	s := p.selection
	if s == nil {
		p.fail(at, "%s outside switch", n.Kind)
		return
	}
	if entersArrayScope(s.active, p.activeArrays()) {
		p.fail(at, "switch enters scope of variable-length array")
		return
	}
	if n.Kind == parse.StmtDefault {
		out.kind = defaultStmt
		if s.hasDefault {
			p.fail(at, "duplicate default")
			return
		}
		s.hasDefault = true
	} else {
		var v uint64
		var typ Type
		if x := p.checkExpression(n.Value.Expr, 0); x.scalar() && !x.typ.real() {
			v, typ = p.constantTreeValue(x)
		} else {
			p.invalidClause(&n.Value)
			return
		}
		if p.failed {
			return
		}
		// Compare case values after conversion to the promoted selector type.
		v = uint64(signedValue(v, typ)) & (1<<(8*scalarSize(s.typ)) - 1)
		if line, ok := s.caseLines[v]; ok {
			p.fail(at, "duplicate case value (first on line %d)", line)
			return
		}
		s.caseLines[v] = at.Line
		out.kind = caseStmt
		out.caseValue = v
	}

	return
}

// MinTableCases is the smallest case count considered for a jump table.
const MinTableCases = 5

// Emit the body in fallthrough order to collect every case target before
// generating the comparisons.
func (p *lowerer) selection(n *checkedStatement) {
	at := n.at
	x := p.lowerExpression(n.test)
	if p.failed {
		return
	}
	typ := p.fn.Temps[x]
	s := &switchTargets{typ: max(Int, typ), fallback: -1}

	// IR temporaries cannot cross basic blocks. Save the expression once.
	// Dispatch finishes before entering any nested switch, so selections
	// of the same width and signedness in a function share a frame slot.
	name := fmt.Sprintf("@%s.switch.%d", p.fn.Name, typ)
	if !slices.ContainsFunc(p.fn.Locals, func(l Global) bool { return l.Name == name }) {
		p.fn.Locals = append(p.fn.Locals, Global{Name: name, Type: typ})
	}
	p.emit(Inst{Op: OpStore, Name: name, X: x, Line: at.Line})
	dispatch := p.emit(Inst{Op: OpJmp, Line: at.Line})
	scope := &loopTargets{outer: p.loop, selection: s}
	p.loop = scope
	p.lowerStatement(n.body)
	p.loop = scope.outer

	// Short chains can consume the selector directly in A. Keep the
	// separate dispatch block for potential tables, which need a saved
	// selector register to compute the three-byte table offset.
	front := len(s.cases) < MinTableCases
	exit := -1
	if !front {
		exit = p.emit(Inst{Op: OpJmp, Line: at.Line})
		p.patch(dispatch)
		p.fn.Code[dispatch].CaseFirst = true
	}
	start := p.pc()
	for _, c := range s.cases {
		y := p.value(typ, Inst{Op: OpLoad, Name: name, Line: c.at.Line})
		z := p.value(s.typ, Inst{Op: OpConst, Value: c.value, Line: c.at.Line})
		ne := p.binary(OpNe, c.at, y, z)
		p.emit(Inst{Op: OpJz, X: ne, Target: c.target, Line: c.at.Line})
	}
	if s.fallback >= 0 {
		p.emit(Inst{Op: OpJmp, Target: s.fallback, Line: at.Line})
	} else if front {
		// After removing the tests, start is the first PC past the body.
		p.emit(Inst{Op: OpJmp, Target: start, Line: at.Line})
	}
	if front {
		if p.switches == nil {
			p.switches = make(map[int][]Inst)
		}
		p.switches[dispatch] = slices.Clone(p.fn.Code[start:])
		p.fn.Code = p.fn.Code[:start]
	} else {
		p.patch(exit)
	}
	p.patch(scope.breaks...)
}

// Replace entry jumps with straight-line comparison chains after resolving
// labels. Remap all branches once, including gotos into a case body and
// branches spanning multiple nested switches.
func (p *lowerer) placeDispatch() {
	if len(p.switches) == 0 {
		return
	}
	old := p.fn.Code
	pcs := make([]int, len(old))
	size := len(old)
	for _, tests := range p.switches {
		size += len(tests) - 1
	}
	code := make([]Inst, 0, size)
	for pc, i := range old {
		pcs[pc] = len(code)
		if tests, ok := p.switches[pc]; ok {
			code = append(code, tests...)
		} else {
			code = append(code, i)
		}
	}
	for k, i := range code {
		if i.Op == OpJmp || i.Op == OpJz {
			code[k].Target = pcs[i.Target]
		}
	}
	p.fn.Code = code
}
