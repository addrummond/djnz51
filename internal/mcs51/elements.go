package mcs51

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/ir"
)

func (s *SourceListing) recordArrays(objects []ir.Object) {
	for _, o := range objects {
		if o.Array && !o.Union && len(o.Members) == 1 && o.Members[0] == o.Name {
			s.Arrays[o.Name] = o.Size
		}
	}
}

// Element describes a byte assignment before scalar replacement. Match
// the expression as well as its origin because several initializers can
// share one line and conversions can point at the declaration instead.
type Element struct {
	Symbol, Name, Expression string
	Index                    int
}

// ByteExpression is the common matching key for source and machine
// operations. Instruction selection may reverse commutative operands.
func ByteExpression(x, op, y string) string {
	if op != ">>" && x > y {
		x, y = y, x
	}
	if op == "+" && x == "0x00" {
		return y
	}
	if op == "+" && y == "0x00" {
		return x
	}
	return "(" + x + " " + op + " " + y + ")"
}

func (s *SourceListing) recordElements(f ir.Func) {
	if len(f.Objects) == 0 {
		return
	}
	type term struct {
		expr    string
		line    int
		literal bool
		value   uint64
	}
	values := make(map[int]term)
	for _, i := range f.Code {
		x, y := values[i.X], values[i.Y]
		switch i.Op {
		case ir.OpConst:
			values[i.Dst] = term{fmt.Sprintf("0x%02X", i.Value), i.Line, true, i.Value}
		case ir.OpParam:
			if f.Temps[i.Dst].Width() == 1 {
				values[i.Dst] = term{expr: sourceVariable(f, i).Name, line: i.Line}
			}
		case ir.OpConv:
			values[i.Dst] = x
		case ir.OpAdd, ir.OpAnd, ir.OpOr, ir.OpXor, ir.OpShr:
			if x.expr == "" || y.expr == "" || len(x.expr)+len(y.expr) > 64 {
				continue
			}
			if i.Op == ir.OpAdd && x.literal && x.value == 0 {
				values[i.Dst] = y
				continue
			}
			op := map[ir.Operation]string{ir.OpAdd: "+", ir.OpAnd: "&", ir.OpOr: "|", ir.OpXor: "^", ir.OpShr: ">>"}[i.Op]
			values[i.Dst] = term{expr: ByteExpression(x.expr, op, y.expr), line: i.Line}
		case ir.OpAStore:
			if x.expr == "" || !y.literal || y.value >= uint64(s.Arrays[i.Name]) || f.Temps[i.X].Width() != 1 {
				continue
			}
			name := sourceName(i.Name, f.Arguments)
			if name == "" {
				continue
			}
			loc := Origin{f.SourceFile(x.line), f.Name, x.line}
			s.Elements[loc] = append(s.Elements[loc], Element{i.Name, name, x.expr, int(y.value)})
		}
	}
}
