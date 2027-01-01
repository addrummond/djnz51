package listing

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/mcs51"
)

// Register identities are local to one straight-line path. A read-modify-
// write operand belongs to both the incoming and outgoing live ranges.
type registerUse struct {
	Name, Meaning string
	Read, Write   int
}

type value struct {
	id          int
	detail      string
	expr, label string
}

func (v value) description() string {
	if v.detail != "" {
		return v.detail
	}
	return v.label
}

func register(s string) bool {
	return s == "A" || len(s) == 2 && s[0] == 'R' && s[1] >= '0' && s[1] <= '7'
}

func (f *function) addSummary(text string) {
	if !slices.Contains(f.Summary, text) {
		f.Summary = append(f.Summary, text)
	}
}

type flow struct {
	fn      *function
	src     *mcs51.SourceListing
	layout  mcs51.Map
	origins map[int][]mcs51.Origin
	regs    map[string]value
	next    int
}

func (s *flow) define(name string, v value) value {
	s.next++
	v.id = s.next
	s.regs[name] = v
	return v
}

func (s *flow) immediate(arg string, refs []mcs51.Origin) value {
	if len(arg) != 5 || !strings.HasPrefix(arg, "#0x") {
		return value{}
	}
	n, err := strconv.ParseUint(arg[1:], 0, 8)
	if err != nil {
		return value{}
	}
	v := value{expr: arg[1:], label: arg[1:]}
	for j, ref := range refs {
		name := s.src.Sources.ConstantName(ref.File, ref.Line, byte(n))
		if name == "" || j > 0 && name != v.label {
			v.label = v.expr
			break
		}
		v.label = name
	}
	return v
}

func (s *flow) element(v value, refs []mcs51.Origin) string {
	var found mcs51.Element
	for _, ref := range refs {
		if ref.Function != s.fn.Name {
			continue
		}
		for _, e := range s.src.Elements[ref] {
			if e.Expression != v.expr {
				continue
			}
			if found.Name != "" && found != e {
				return ""
			}
			found = e
		}
	}
	if found.Name == "" {
		return ""
	}
	if _, ok := s.layout.Locations[found.Symbol]; !ok && s.layout.Overlays[found.Symbol] == "" {
		s.fn.addSummary(fmt.Sprintf("%s · %s, no RAM allocated", found.Name, byteOffset(uint64(s.src.Arrays[found.Symbol]))))
	}
	return fmt.Sprintf("%s[%d]", found.Name, found.Index)
}

func (s *flow) arrayName(dst, note string, refs []mcs51.Origin) string {
	name, ok := strings.CutPrefix(note, dst+" ")
	if !ok || !strings.HasSuffix(name, "]") || strings.Contains(name, ",") {
		return ""
	}
	for _, ref := range refs {
		for _, v := range s.src.Variables[ref] {
			if s.src.Arrays[v.Symbol] > 0 && v.Width == 1 && strings.HasPrefix(name, v.Name+"[") {
				return name
			}
		}
	}
	return ""
}

func (s *flow) step(r *instruction) {
	if r.Handwritten {
		clear(s.regs)
		return
	}
	op, args, _ := strings.Cut(r.Op, " ")
	dst, src, _ := strings.Cut(args, ", ")
	refs := s.origins[r.PC]
	x, y := s.regs[dst], s.regs[src]
	if strings.HasPrefix(src, "#") {
		y = s.immediate(src, refs)
	}
	var result value
	switch op {
	case "MOV":
		result = y
		if !register(dst) {
			if name := s.arrayName(dst, r.Note, refs); name != "" && y.label != "" {
				r.Meaning = name + " = " + y.label
				r.SourceHint = ""
			} else if strings.HasPrefix(src, "#") && y.expr != y.label && r.Note == "" {
				r.Meaning = y.label
			}
			// Direct addresses can alias the active register bank or ACC.
			if n, err := strconv.ParseUint(dst, 0, 8); err == nil {
				if n < 8 || n < 32 && slices.ContainsFunc(s.layout.Interrupts, func(irq mcs51.Interrupt) bool { return irq.Bank == int(n)/8 }) {
					delete(s.regs, "R"+strconv.Itoa(int(n%8)))
				} else if n == 0xe0 {
					delete(s.regs, "A")
				} else if n == 0xd0 {
					clear(s.regs)
				}
			} else if strings.HasPrefix(dst, "@") {
				clear(s.regs)
			}
		} else if y.detail != "" {
			r.Meaning = y.label
		} else if y.label != "" && y.label != y.expr && strings.HasPrefix(src, "#") {
			r.Meaning = y.label
		}
	case "ADD", "ANL", "ORL", "XRL":
		if dst != "A" {
			clear(s.regs)
			return
		}
		sign := map[string]string{"ADD": "+", "ANL": "&", "ORL": "|", "XRL": "^"}[op]
		if x.expr != "" && y.expr != "" && len(x.expr)+len(y.expr) < 60 {
			result.expr = mcs51.ByteExpression(x.expr, sign, y.expr)
			result.label = "(" + x.label + " " + sign + " " + y.label + ")"
			if op == "ANL" && y.expr == "0x0F" && strings.HasPrefix(x.expr, "swap(") && strings.HasPrefix(x.label, "swap(") {
				result.expr = "(" + x.expr[5:len(x.expr)-1] + " >> 0x04)"
				result.label = "(" + x.label[5:len(x.label)-1] + " >> 4)"
			}
			if op == "ADD" && (register(src) || y.label != y.expr) {
				r.Meaning = "+ " + y.label
			} else if !strings.HasPrefix(x.label, "0x") {
				r.Meaning = strings.TrimSuffix(result.label[1:], ")")
			}
		}
	case "SWAP":
		if x.expr != "" && len(x.expr) < 60 {
			result = value{expr: "swap(" + x.expr + ")", label: "swap(" + x.label + ")"}
		}
	case "CLR":
		if dst == "C" {
			return
		}
		if dst != "A" {
			clear(s.regs)
			return
		}
		result = value{expr: "0x00", label: "0x00"}
	case "NOP":
		return
	default:
		clear(s.regs)
		return
	}
	if register(dst) {
		if result.expr != "" {
			if name := s.element(result, refs); name != "" && result.label != name {
				rhs := result.label
				if strings.HasPrefix(rhs, "(") && strings.HasSuffix(rhs, ")") {
					rhs = rhs[1 : len(rhs)-1]
				}
				result.detail = name + " = " + rhs
				r.Meaning = result.detail
				result.label = name
			}
		}
		out := s.define(dst, result)
		use := registerUse{Name: dst, Write: out.id, Meaning: out.description()}
		if op != "MOV" && op != "CLR" {
			use.Read = x.id
		}
		r.Registers = append(r.Registers, use)
	}
	if register(src) && y.id != 0 {
		r.Registers = append(r.Registers, registerUse{Name: src, Read: y.id, Meaning: y.description()})
	}
}

type outlineSites struct {
	count, bytes int
	hasJump      bool
	owners       []string
}

func (sites outlineSites) summary(body []instruction, owner string) string {
	pc := body[0].PC
	last := body[len(body)-1]
	size := endPC(last) - pc
	text := fmt.Sprintf("Extracted shared code at 0x%04X · %d call site", pc, sites.count)
	if sites.count != 1 {
		text += "s"
	}
	// Compare with copies at the linked instruction widths. A tail jump
	// replaces a call whose original encoding cannot be inferred here.
	saved := sites.count*(last.PC-pc) - size - sites.bytes
	if last.Op == "RET" && !sites.hasJump && saved > 0 {
		text += " · " + byteOffset(uint64(saved)) + " saved"
	} else {
		text += " · " + byteOffset(uint64(size)) + " of shared code"
	}
	var others []string
	for _, name := range sites.owners {
		if name != owner {
			others = append(others, name)
		}
	}
	if len(others) > 0 {
		text += " · shared with " + strings.Join(others, ", ")
	}
	return text
}

// Only expand linker-labelled helpers with a known end. A call to an
// ordinary C function invalidates the register facts, as does a branch.
func (r *report) describeValues(src *mcs51.SourceListing, m mcs51.Map, origins map[int][]mcs51.Origin) {
	starts := map[int]bool{}
	for name, pc := range m.Code {
		if strings.HasPrefix(name, "@outline.") {
			starts[pc] = true
		}
	}
	targets := map[int]bool{}
	users := map[int]outlineSites{}
	for _, row := range r.Rows {
		if row.Target >= 0 {
			targets[row.Target] = true
		}
		if starts[row.Target] {
			sites := users[row.Target]
			sites.count++
			sites.bytes += endPC(row) - row.PC
			if row.Op != "ACALL" && row.Op != "LCALL" {
				sites.hasJump = true
			}
			if row.Owner != "" && !slices.Contains(sites.owners, row.Owner) {
				sites.owners = append(sites.owners, row.Owner)
			}
			users[row.Target] = sites
		}
	}
	bodies := map[int][]instruction{}
	for i, row := range r.Rows {
		if !starts[row.PC] {
			continue
		}
		for j := i; j < len(r.Rows); j++ {
			cur := r.Rows[j]
			if cur.Owner != "" || j > i && (starts[cur.PC] || cur.PC != endPC(r.Rows[j-1])) {
				break
			}
			if cur.Op == "RET" || cur.Op == "AJMP" || cur.Op == "LJMP" || cur.Op == "SJMP" {
				bodies[row.PC] = r.Rows[i : j+1]
				break
			}
			if cur.Target >= 0 && cur.Op != "ACALL" && cur.Op != "LCALL" {
				break
			}
		}
	}
	fns := map[string]*function{}
	for j := range r.Functions {
		f := &r.Functions[j]
		fns[f.Name] = f
	}
	s := flow{src: src, layout: m, origins: origins, regs: map[string]value{}}
	for i := range r.Rows {
		row := &r.Rows[i]
		f := fns[row.Owner]
		if f == nil {
			continue
		}
		if f != s.fn || targets[row.PC] || i > 0 && endPC(r.Rows[i-1]) != row.PC {
			clear(s.regs)
		}
		s.fn = f
		if row.PC == f.PC {
			for _, a := range f.Arguments {
				name, reg, _ := strings.Cut(a, " → ")
				if register(reg) {
					if f.EntryValues == nil {
						f.EntryValues = map[string]int{}
					}
					f.EntryValues[a] = s.define(reg, value{expr: name, label: name}).id
				}
			}
		}
		if body := bodies[row.Target]; len(body) > 0 {
			row.Expansion = slices.Clone(body)
			for j := range row.Expansion {
				part := &row.Expansion[j]
				if part.Op != "RET" {
					s.step(part)
				}
			}
			f.addSummary(users[row.Target].summary(body, f.Name))
			if row.Op != "ACALL" && row.Op != "LCALL" {
				clear(s.regs)
			}
		} else {
			s.step(row)
		}
		if row.Optimization != "" && row.Substitution == "" {
			f.addSummary(row.Optimization)
		}
		if row.Origin != "" && row.Origin != row.Owner {
			f.addSummary("Inlined " + row.Origin)
		}
		for _, tr := range src.Traces {
			if tr.Function != row.Origin {
				continue
			}
			if len(tr.Arguments) > 0 {
				f.addSummary(tr.Function + " specialized for " + strings.Join(tr.Arguments, ", "))
			}
			if tr.Iterations > 0 {
				f.addSummary(fmt.Sprintf("%s loop unrolled · %d iterations", tr.Function, tr.Iterations))
			}
			for _, id := range tr.Guards {
				ref := src.References[id]
				if ref.Line > 0 {
					_, line := src.Sources.Physical(ref.File, ref.Line)
					f.addSummary(fmt.Sprintf("%s condition at L%d evaluated at compile time", tr.Function, line))
				}
			}
		}
	}
}

func endPC(r instruction) int { return r.PC + 1 + strings.Count(r.Bytes, " ") }
