package asm51

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var implicitAccumulator = regexp.MustCompile(`\b(A|ACC|AB)\b`)

func alternatives(operands []Operand) (map[string]int, [][]string, error) {
	names := map[string]int{}
	choices := make([][]string, len(operands))
	for j, o := range operands {
		if o.Name != "" {
			if _, seen := names[o.Name]; seen {
				return nil, nil, fmt.Errorf("duplicate operand %s", o.Name)
			}
			names[o.Name] = j
		}
		c := o.Constraint
		if c == "" {
			c = "radp"
			if o.Immediate != nil {
				c = "iradp"
			}
		}
		if c == "bit" || c == "c" {
			choices[j] = []string{c}
			continue
		}
		// A literal that fits the instruction avoids a setup move.
		if o.Immediate != nil && strings.Contains(c, "i") {
			choices[j] = append(choices[j], "i")
		}
		for _, k := range c {
			if !strings.ContainsRune("abrdpi", k) || k == 'i' && o.Output >= 0 {
				return nil, nil, fmt.Errorf("invalid constraint %q", c)
			}
			if k != 'i' {
				choices[j] = append(choices[j], string(k))
			}
		}
		if len(choices[j]) == 0 {
			return nil, nil, fmt.Errorf("expected immediate operand")
		}
	}
	return names, choices, nil
}

// Explicit register names reserve their locations before assigning
// placeholders. A B operand and the scratch bits of B share one byte.
func reserved(raw string, clobbers []string) (map[string]bool, error) {
	busy := map[string]bool{}
	for _, s := range clobbers {
		k := strings.ToUpper(s)
		switch k {
		case "ACC":
			k = "A"
		case "CC":
			k = "C"
		case "A", "B", "C", "DPTR", "DPL", "DPH", "MEMORY", "R0", "R1", "R2", "R3", "R4", "R5", "R6", "R7":
		default:
			return nil, fmt.Errorf("invalid clobber %q", s)
		}
		busy[k] = true
	}
	for _, s := range fixed.FindAllString(raw, -1) {
		if s == "B" || s == "AB" {
			busy["bits"] = true
		} else {
			busy[s] = true
		}
	}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return strings.ContainsRune(" ,\n\t/:", r) }) {
		if v, ok := address(part, true); ok && v&248 == 240 {
			busy["bits"] = true
		}
		if v, ok := address(part, false); ok && v == 240 {
			busy["bits"] = true
		}
	}
	return busy, nil
}

func resolve(template string, names map[string]int, repl []string, scratch int) ([]Row, error) {
	var bad string
	resolved := placeholder.ReplaceAllStringFunc(template, func(s string) string {
		n, err := strconv.Atoi(s[1:])
		if s[1] == '[' {
			var ok bool
			n, ok = names[s[2:len(s)-1]]
			if !ok {
				bad = s
				return ""
			}
		} else if err != nil || n >= len(repl) {
			bad = s
			return ""
		}
		return repl[n]
	})
	if bad != "" {
		return nil, fmt.Errorf("unknown operand %s", bad)
	}
	return assemble(strings.Split(strings.ToUpper(resolved), "\n"), scratch)
}

// Allocate distinct locations even for write-only outputs. Thus an output
// may be written before the last input is consumed anywhere in the block.
func Bind(template string, operands []Operand, clobbers []string) (*Block, error) {
	if len(operands) > 32 {
		return nil, fmt.Errorf("too many assembly operands (maximum 32)")
	}
	names, choices, err := alternatives(operands)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(template, "\n")
	for k, line := range lines {
		line, _, _ = strings.Cut(line, ";")
		lines[k] = strings.TrimSpace(line)
	}
	template = strings.Join(lines, "\n")
	raw := strings.ToUpper(placeholder.ReplaceAllString(template, ""))
	if strings.ContainsAny(raw, "%\x00") || strings.Contains(raw, "$D") {
		return nil, fmt.Errorf("invalid assembly placeholder")
	}
	busy, err := reserved(raw, clobbers)
	if err != nil {
		return nil, err
	}
	b := &Block{Bindings: make([]Binding, len(operands))}
	repl := make([]string, len(operands))
	implicitA := implicitAccumulator.MatchString(raw)
	var reason error
	// Bound the search even for pathological lists of alternatives.
	const maxAttempts = 16384
	attempts := 0
	var bind func(int, int, int) bool
	bind = func(j, d, bits int) bool {
		attempts++
		if attempts > maxAttempts {
			reason = fmt.Errorf("too many assembly constraint alternatives")
			return false
		}
		if j == len(operands) {
			rows, err := resolve(template, names, repl, d)
			if err != nil {
				reason = err
				return false
			}
			b.Registers = registers(rows, clobbers)
			b.Rows = rows
			b.Scratch = d
			return true
		}
		o := operands[j]
		for _, kind := range choices[j] {
			x := Binding{Kind: kind, Input: o.Input, Output: o.Output}
			key := strings.ToUpper(kind)
			text := key
			nd, nb := d, bits
			switch kind {
			case "a":
				if o.Constraint == "" && implicitA {
					continue
				}
			case "i":
				key = ""
				text = fmt.Sprintf("#0x%02X", *o.Immediate)
			case "d":
				key = ""
				text = fmt.Sprintf("$D%d", d)
				x.Index = d
				nd++
			case "bit":
				if busy["bits"] || busy["B"] || bits >= 8 {
					continue
				}
				key = ""
				text = fmt.Sprintf("B.%d", bits)
				x.Index = bits
				nb++
			case "b":
				if bits > 0 {
					continue
				}
			case "r", "p":
				order := []int{5, 4, 3, 2, 6, 7, 0, 1}
				if kind == "p" {
					order = []int{0, 1}
				}
				for _, r := range order {
					key = "R" + strconv.Itoa(r)
					if !busy[key] {
						text = key
						x.Index = r
						break
					}
				}
			}
			if busy[key] {
				continue
			}
			repl[j] = text
			b.Bindings[j] = x
			if key != "" {
				busy[key] = true
			}
			if attempts > maxAttempts {
				return false
			}
			if bind(j+1, nd, nb) {
				return true
			}
			delete(busy, key)
		}
		return false
	}
	if bind(0, 0, 0) {
		if len(b.Rows) == 0 {
			return nil, fmt.Errorf("expected an assembly instruction")
		}
		return b, nil
	}
	if reason != nil {
		return nil, reason
	}
	return nil, fmt.Errorf("conflicting assembly operands or clobbers")
}

// Record all referenced working registers, including implicit destinations,
// for promotion across calls and interrupt saves. Reading a register also
// reserves it. A and PSW are always saved by the interrupt prologue.
func registers(rows []Row, clobbers []string) []int {
	var used [256]bool
	mark := func(s string) {
		switch s {
		case "DPTR", "@DPTR", "@A+DPTR":
			used[130], used[131] = true, true
		case "DPL":
			used[130] = true
		case "DPH":
			used[131] = true
		case "AB", "B":
			used[240] = true
		default:
			s = strings.TrimPrefix(s, "@")
			if len(s) == 2 && s[0] == 'R' && s[1] >= '0' && s[1] <= '7' {
				used[s[1]-'0'] = true
			}
		}
	}
	for _, s := range clobbers {
		mark(strings.ToUpper(s))
	}
	for _, row := range rows {
		form := Form(row.Bytes[0])
		_, args := split(form)
		for _, arg := range args {
			mark(arg)
		}
		if strings.Contains(form, "^") && row.Bytes[1]&248 == 240 {
			used[240] = true
		}
		if strings.Contains(form, "%") {
			markDirect := func(v byte) {
				if v == 130 || v == 131 || v == 240 {
					used[v] = true
				}
			}
			markDirect(row.Bytes[1])
			if row.Bytes[0] == 0x85 {
				markDirect(row.Bytes[2])
			}
		}
	}
	var regs []int
	for r, ok := range used {
		if ok {
			regs = append(regs, r)
		}
	}
	return regs
}
