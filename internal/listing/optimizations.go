package listing

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
)

type remark struct {
	File, Line int
	Kind, Text string
	FalseTest  bool `json:",omitempty"`
}

type counter struct {
	Name             string
	Start, End, Slot int
	Register         bool
	Values           []string
}

func byteOffset(n uint64) string {
	if n == 1 {
		return "1 byte"
	}
	return fmt.Sprintf("%d bytes", n)
}

func (r *report) annotate(src *mcs51.SourceListing, marks map[int]*ir.Optimization, image ihex.Image, fileID func(string) int) {
	seen := map[remark]bool{}
	add := func(ref int, note remark) {
		loc, ok := src.References[ref]
		if !ok || loc.Line <= 0 {
			return
		}
		path, line := src.Sources.Physical(loc.File, loc.Line)
		note.File, note.Line = fileID(path), line
		if !seen[note] {
			r.Remarks = append(r.Remarks, note)
			seen[note] = true
		}
	}
	for _, fold := range src.SlotFolds {
		add(fold.Ref, remark{Kind: "Folded to constant", Text: fmt.Sprintf("thrd_current() = %d in %s", fold.Slot, fold.Function)})
	}
	// Copies of a loop and subexpressions on a single line can fold
	// in different directions. Only mark a test false if every recorded outcome agrees.
	type sourceLine struct{ file, line int }
	position := func(loc mcs51.Origin) sourceLine {
		path, line := src.Sources.Physical(loc.File, loc.Line)
		return sourceLine{fileID(path), line}
	}
	outcomes := map[sourceLine]int{}
	for _, test := range src.RemovedTests {
		loc, ok := src.References[test.Ref]
		if !ok {
			continue
		}
		key := position(loc)
		if test.True {
			outcomes[key] |= 1
		} else {
			outcomes[key] |= 2
		}
	}
	for _, test := range src.RemovedTests {
		loc, ok := src.References[test.Ref]
		if !ok {
			continue
		}
		text := fmt.Sprintf("Condition proven %t here", test.True)
		outcome := outcomes[position(loc)]
		if outcome == 3 {
			text = "Tests on this line folded to different results at compile time."
		}
		add(test.Ref, remark{Kind: "Test removed", Text: text, FalseTest: outcome == 2})
	}
	if len(src.Unreachable) > 0 {
		for _, row := range r.Rows {
			outcomes[sourceLine{row.File, row.Line}] |= 4
			for _, other := range row.Others {
				outcomes[sourceLine{other.File, other.Line}] |= 4
			}
		}
		for _, loc := range src.Unreachable {
			key := position(loc)
			if key.line <= 0 || outcomes[key] != 0 {
				continue
			}
			r.Remarks = append(r.Remarks, remark{File: key.file, Line: key.line, Kind: "Branch removed", Text: "The compiler proved this path unreachable during partial evaluation."})
			outcomes[key] = 4
		}
	}
	entries := map[int][]int{}
	for _, row := range r.Rows {
		if row.Target >= 0 {
			entries[row.Target] = append(entries[row.Target], row.PC)
		}
	}
	var prev *ir.Optimization
	for i := range r.Rows {
		row := &r.Rows[i]
		m := marks[row.PC]
		first := m != prev
		prev = m
		if m == nil || len(row.Others) > 0 || row.Handwritten {
			continue
		}
		name := m.Symbol
		switch m.Kind {
		case "state store", "state test":
			if !first || len(m.Values) != 1 {
				continue
			}
			verb := "Store"
			if m.Kind == "state test" {
				verb = "Test"
			}
			row.Optimization = fmt.Sprintf("%s state %s encoded as byte %d", verb, m.Values[0], m.First)
			add(m.Header, remark{Kind: "Compact state", Text: row.Optimization})
		case "unrolled":
			if name == "" || len(m.Values) != 1 {
				continue
			}
			add(m.Header, remark{Kind: "Unrolled", Text: fmt.Sprintf("%d copies with %s substituted", m.Count, name)})
			row.Substitution = name + " = " + m.Values[0]
			if first {
				row.Optimization = fmt.Sprintf("Iteration %d of %d · %s", m.Iteration, m.Count, row.Substitution)
			}
		case "countdown", "decrement":
			row.SourceHint = ""
			if name == "" {
				continue
			}
			text := fmt.Sprintf("Countdown for %s starts at %d", name, m.Count)
			add(m.Header, remark{Kind: "Countdown", Text: text})
			if m.Kind == "decrement" {
				text = "Decrement remaining count for " + name
				if strings.HasPrefix(row.Op, "DJNZ ") {
					r.trackCounter(i, m, marks, image, entries)
				}
			}
			if first {
				row.Optimization = text
			}
		case "initial", "advance":
			row.SourceHint = ""
			if !first {
				continue
			}
			start := fmt.Sprintf("Derived value starts at %d", m.First)
			if name != "" {
				start = fmt.Sprintf("Pointer to %s + %s", name, byteOffset(m.First))
			}
			sign := "+"
			if m.Subtract {
				sign = "−"
			}
			step := fmt.Sprintf("Derived value %s= %d", sign, m.Step)
			if name != "" {
				step = fmt.Sprintf("Pointer into %s %s= %s", name, sign, byteOffset(m.Step))
			}
			add(m.Header, remark{Kind: "Strength reduced", Text: start + " · " + step})
			if m.Kind == "initial" {
				row.Optimization = start
			} else {
				row.Optimization = step
			}
		}
	}
}

// A stopped PC precedes execution of its instruction, including DJNZ.
// Require a contiguous, single-entry body and matching immediate setup
// in the same location. Outlined or relaxed loops can lose this proof.
func (r *report) trackCounter(i int, m *ir.Optimization, marks map[int]*ir.Optimization, image ihex.Image, entries map[int][]int) {
	end := r.Rows[i]
	if end.Target < 0 || end.Target > end.PC || m.Count < 1 || m.Count > 256 || len(m.Values) != m.Count {
		return
	}
	c := counter{Name: m.Symbol, Start: end.Target, End: end.PC, Values: m.Values}
	pc := uint32(end.PC)
	op := image[pc]
	switch {
	case op >= 0xd8 && op <= 0xdf:
		c.Register = true
		c.Slot = int(op & 7)
	case op == 0xd5 && image[pc+1] < 128:
		c.Slot = int(image[pc+1])
	default:
		return
	}
	for j := i; j > 0; j-- {
		row, prior := r.Rows[j], r.Rows[j-1]
		if row.PC < c.Start || len(row.Others) > 0 || row.Handwritten || row.Owner != end.Owner || prior.PC+(len(prior.Bytes)+1)/3 != row.PC || strings.HasPrefix(row.Op, "DB ") {
			return
		}
		for _, from := range entries[row.PC] {
			if from < c.Start || from > c.End {
				return
			}
		}
		if row.PC != c.Start {
			continue
		}
		init := marks[prior.PC]
		if init == nil || init.Kind != "countdown" || init.Header != m.Header || init.Symbol != m.Symbol || prior.Owner != end.Owner || len(prior.Others) > 0 {
			return
		}
		p := uint32(prior.PC)
		if c.Register && image[p] == 0x78+byte(c.Slot) && image[p+1] == byte(m.Count) ||
			!c.Register && image[p] == 0x75 && image[p+1] == byte(c.Slot) && image[p+2] == byte(m.Count) {
			r.Counters = append(r.Counters, c)
		}
		return
	}
}
