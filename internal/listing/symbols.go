package listing

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/device"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/place"
)

type operand struct {
	addr int
	bit  bool
}
type symbols struct {
	registers map[byte][]device.Register
	global    map[operand]string
	scoped    map[mcs51.Origin]map[operand]string
}

// Several globals can alias a peripheral address, and frame slots are
// shared across functions and lifetimes. Prefer a unique reference from
// the current source statement. Never guess among aliases.
func addName(names map[operand]string, key operand, name string) {
	if old, ok := names[key]; ok && old != name {
		name = ""
	}
	names[key] = name
}

func newSymbols(m mcs51.Map, src *mcs51.SourceListing) symbols {
	s := symbols{global: map[operand]string{}, scoped: map[mcs51.Origin]map[operand]string{}}
	if m.Device().CIP51() {
		s.registers = map[byte][]device.Register{}
		for _, r := range m.Device().Registers() {
			if r.Page != "rtc" {
				s.registers[r.Address] = append(s.registers[r.Address], r)
			}
		}
	}
	for name, loc := range m.Locations {
		if strings.ContainsAny(name, ".@$") {
			continue
		}
		switch loc.Space {
		case place.SFR, place.DATA, place.BIT, place.SBIT:
			addName(s.global, operand{loc.Address, loc.Space.IsBit()}, name)
		}
	}
	for ref, vars := range src.Variables {
		names := map[operand]string{}
		for _, v := range vars {
			loc, ok := m.Locations[v.Symbol]
			if !ok || (loc.Space != place.DATA && loc.Space != place.SFR && loc.Space != place.BIT && loc.Space != place.SBIT) {
				continue
			}
			if m.StateValues[v.Symbol] != nil {
				v.Width = 1
			} else if n, compact := m.PointerBytes[v.Symbol]; compact {
				v.Width = n
			}
			if n := src.Arrays[v.Symbol]; n > 0 && loc.Space == place.DATA && v.Width == 1 {
				for j := 0; j < min(n, m.StorageBytes[v.Symbol], 128-loc.Address); j++ {
					addName(names, operand{loc.Address + j, false}, fmt.Sprintf("%s[%d]", v.Name, j))
				}
				continue
			}
			for j := range v.Width {
				name := v.Name
				if v.Width > 1 {
					name += fmt.Sprintf("[%d]", j)
				}
				addName(names, operand{loc.Address + j, loc.Space.IsBit()}, name)
			}
		}
		s.scoped[ref] = names
	}
	return s
}

// Only direct byte and bit operands have stable addresses. In particular,
// don't treat an immediate byte or relative branch displacement as RAM.
func (s symbols) note(b []byte, ref mcs51.Origin) string {
	if len(b) < 2 {
		return ""
	}
	var notes []string
	add := func(addr byte, bit bool) {
		k := operand{int(addr), bit}
		name, ok := s.scoped[ref][k]
		if !ok {
			name = s.global[k]
		}
		base := addr
		if bit {
			base &= 0xf8
		}
		regs := s.registers[base]
		if len(regs) > 1 && !ok {
			// Without a source binding the current SFR page is unknown.
			var aliases []string
			for _, r := range regs {
				aliases = append(aliases, r.Name+" (page "+r.Page+")")
			}
			name = strings.Join(aliases, " / ")
		}
		for _, r := range regs {
			if len(regs) > 1 && name != r.Name {
				continue
			}
			if bit {
				if name == "" {
					for _, f := range r.Fields {
						if f.Mask == 1<<(addr&7) {
							name = r.BitName(f)
						}
					}
				}
			} else {
				if name == "" {
					name = r.Name
				}
				if name == r.Name && len(b) == 3 && b[0] == 0x75 {
					name += decodeWrite(r, b[2])
				}
			}
		}
		if name != "" {
			notes = append(notes, fmt.Sprintf("0x%02X %s", addr, name))
		}
	}
	switch b[0] {
	case 0x85:
		add(b[2], false)
		add(b[1], false)
	case 0x72, 0x82, 0xa0, 0xb0, 0x10, 0x20, 0x30, 0x92, 0xa2, 0xb2, 0xc2, 0xd2:
		add(b[1], true)
	default:
		if strings.Contains(asm51.Form(b[0]), "%") {
			add(b[1], false)
		}
	}
	return strings.Join(notes, ", ")
}

// Decode named settings in MOV direct,#imm. The immediate is the value
// written, which can differ from the value subsequently read back.
func decodeWrite(r device.Register, value byte) string {
	var settings []string
	for _, f := range r.Fields {
		if f.Access == "R" {
			continue
		}
		n := int(value&f.Mask) >> f.Shift()
		if f.Mask>>f.Shift() == 1 && n == 0 {
			continue
		}
		for _, v := range f.Values {
			if v.Code == n {
				settings = append(settings, f.Name+"="+v.Name)
				break
			}
		}
	}
	if len(settings) == 0 {
		return ""
	}
	return " · " + strings.Join(settings, ", ")
}
