package ir

import "strconv"

// Optimization travels with an operation, independently of its source
// location. Several unrolled copies can share the same source reference.
// The values are decimal strings to preserve all 64 bits in the browser.
type Optimization struct {
	Kind             string
	Symbol           string
	Header           int
	Values           []string
	Iteration, Count int
	First, Step      uint64
	Subtract         bool
}

// A removed condition has no surviving instruction to carry its note.
type RemovedTest struct {
	Ref  int
	True bool
}

func (p *Program) removedTest(i Inst, truth bool) {
	if p.Listing && i.Line > 0 && i.Optimization == nil {
		p.RemovedTests = append(p.RemovedTests, RemovedTest{i.Line, truth})
	}
}

func (l *countedLoop) description(f *Func, kind string) *Optimization {
	info := &Optimization{Kind: kind, Symbol: l.local.Name, Header: f.Code[l.head].Line, Count: len(l.values)}
	for _, v := range l.values {
		if l.local.Type.Signed() {
			info.Values = append(info.Values, strconv.FormatInt(signedValue(v, l.local.Type), 10))
		} else {
			info.Values = append(info.Values, strconv.FormatUint(v, 10))
		}
	}
	return info
}

func markOperations(code []Inst, note *Optimization) {
	for j := range code {
		code[j].Optimization = note
	}
}
