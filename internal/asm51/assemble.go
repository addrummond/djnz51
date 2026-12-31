package asm51

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Direct operands use offsets into the activation's scratch area. Only
// these recorded bytes need relocation when whole-program placement runs.
type Row struct {
	Bytes  []byte
	Direct []int
}

type Block struct {
	Registers []int
	Rows      []Row
	Bindings  []Binding
	Scratch   int
}

type Binding struct {
	Kind          string
	Index         int
	Input, Output int // -1 if absent
}

type Operand struct {
	Name, Constraint string
	Input, Output    int
	Immediate        *byte
}

var identifier = regexp.MustCompile(`^[A-Z_.$][A-Z_.$0-9]*$`)
var placeholder = regexp.MustCompile(`%([0-9]+|\[[A-Za-z_][A-Za-z_0-9]*\])`)
var fixed = regexp.MustCompile(`\b(R[0-7]|B|AB)\b`)

func number(s string, bits int) (int, bool) {
	base := 10
	if strings.HasPrefix(s, "0X") {
		base = 16
		s = s[2:]
	} else if strings.HasSuffix(s, "H") {
		base = 16
		s = s[:len(s)-1]
	} else if strings.HasPrefix(s, "0B") {
		base = 2
		s = s[2:]
	}
	v, e := strconv.Atoi(s)
	if base != 10 {
		n, err := strconv.ParseUint(s, base, bits)
		v, e = int(n), err
	}
	return v & ((1 << bits) - 1), e == nil && v >= -(1<<(bits-1)) && v < 1<<bits
}

var sfr = map[string]int{"ACC": 224, "B": 240, "DPL": 130, "DPH": 131, "P0": 128, "P1": 144, "P2": 160, "P3": 176, "IE": 168, "IP": 184, "TCON": 136, "SCON": 152, "SBUF": 153}

func address(s string, bit bool) (byte, bool) {
	base, part, dot := strings.Cut(s, ".")
	v, ok := sfr[base]
	if !ok {
		v, ok = number(base, 8)
	}
	if !ok || v < 128 || strings.HasPrefix(base, "-") {
		return 0, false
	}
	if dot {
		k, err := strconv.Atoi(part)
		if !bit || err != nil || k < 0 || k > 7 || v%8 != 0 {
			return 0, false
		}
		v += k
	} else if bit && base != "" && base[0] > '9' {
		return 0, false
	}
	// SP and PSW are compiler-owned. Bit addresses 81h and D1h
	// refer to P0.1 and PSW.1 respectively, not byte registers.
	if bit && v&248 == 208 || !bit && (v == 129 || v == 208) {
		return 0, false
	}
	return byte(v), true
}

func split(line string) (string, []string) {
	fields := strings.Fields(line)
	if len(fields) == 1 {
		return fields[0], nil
	}
	return fields[0], strings.Split(strings.Join(fields[1:], ""), ",")
}

func encode(line string, scratch int) (Row, string, error) {
	op, args := split(line)
	switch op {
	case "RET", "RETI", "PUSH", "POP", "JMP", "AJMP", "LJMP", "LCALL", "ACALL", "ORG", "DB":
		return Row{}, "", fmt.Errorf("%s is forbidden in inline assembly", op)
	}
next:
	for code, form := range forms {
		if form == "" || !strings.HasPrefix(form, op) {
			continue
		}
		name, pattern := split(form)
		if name != op || len(pattern) != len(args) {
			continue
		}
		row := Row{Bytes: []byte{byte(code)}}
		target := ""
		for k, p := range pattern {
			s := args[k]
			switch p {
			case "~":
				if !identifier.MatchString(s) {
					continue next
				}
				target = s
				row.Bytes = append(row.Bytes, 0)
			case "!", "#16":
				if !strings.HasPrefix(s, "#") {
					continue next
				}
				bits := 8
				if p == "#16" {
					bits = 16
				}
				v, ok := number(s[1:], bits)
				if !ok {
					continue next
				}
				if bits == 16 {
					row.Bytes = append(row.Bytes, byte(v>>8))
				}
				row.Bytes = append(row.Bytes, byte(v))
			case "%", "^", "/^":
				if p == "/^" {
					if !strings.HasPrefix(s, "/") {
						continue next
					}
					s = s[1:]
				}
				if strings.HasPrefix(s, "$D") && p == "%" {
					v, err := strconv.Atoi(s[2:])
					if err != nil || v < 0 || v >= scratch {
						continue next
					}
					row.Direct = append(row.Direct, len(row.Bytes))
					row.Bytes = append(row.Bytes, byte(v))
				} else {
					v, ok := address(s, p != "%")
					if !ok {
						continue next
					}
					row.Bytes = append(row.Bytes, v)
				}
			default:
				if p != s {
					continue next
				}
			}
		}
		if code == 0x85 {
			row.Bytes[1], row.Bytes[2] = row.Bytes[2], row.Bytes[1]
			for j, v := range row.Direct {
				row.Direct[j] = 3 - v
			}
		}
		return row, target, nil
	}
	return Row{}, "", fmt.Errorf("invalid or unsupported instruction %q", line)
}

func assemble(lines []string, scratch int) ([]Row, error) {
	var rows []Row
	labels := map[string]int{}
	type fixup struct {
		index, next int
		target      string
	}
	var refs []fixup
	pc := 0
	for _, line := range lines {
		if label, rest, found := strings.Cut(line, ":"); found {
			label = strings.TrimSpace(label)
			if _, exists := labels[label]; exists || !identifier.MatchString(label) {
				return nil, fmt.Errorf("invalid or duplicate label %q", label)
			}
			labels[label] = pc
			line = strings.TrimSpace(rest)
		}
		if line == "" {
			continue
		}
		row, target, err := encode(line, scratch)
		if err != nil {
			return nil, err
		}
		pc += len(row.Bytes)
		if target != "" {
			refs = append(refs, fixup{len(rows), pc, target})
		}
		rows = append(rows, row)
	}
	for _, ref := range refs {
		dst, ok := labels[ref.target]
		if !ok {
			return nil, fmt.Errorf("unknown local label %q", ref.target)
		}
		delta := dst - ref.next
		if delta < -128 || delta > 127 {
			return nil, fmt.Errorf("branch to %s out of range", ref.target)
		}
		b := rows[ref.index].Bytes
		b[len(b)-1] = byte(delta)
	}
	return rows, nil
}

// UsesIndirectMemory reports whether a block may access storage outside
// its declared operands. Direct addresses are limited to SFRs and scratch.
func (b *Block) UsesIndirectMemory() bool {
	for _, row := range b.Rows {
		if len(row.Bytes) > 0 && strings.Contains(Form(row.Bytes[0]), "@") {
			return true
		}
	}
	return false
}
