package mcs51

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// Zero means no change. Input and output use one-based indices so
// a missing map entry describes the ordinary ABI.
type accumulatorABI struct{ input, lane, output int }

// Keep symbolic bases in the image cache. Actual table bytes belong to
// the current listing and can change without rerunning code generation.
type PointerArgument struct {
	Index                      int
	Name, Base, OffsetLocation string
	OffsetBytes                int `json:",omitempty"`
}

type Convention struct {
	Specialized bool              `json:",omitempty"`
	Pointers    []PointerArgument `json:",omitempty"`
	Arguments   []string
	Result      string
}

// Locations are listed low byte first, at the boundary before a callee
// saves its incoming arguments. Account for both allocation passes.
func describeCalls(p *ir.Program, slots map[string]frame, borrowed borrowedParams, selected map[string]accumulatorABI) map[string]Convention {
	out := make(map[string]Convention, len(p.Funcs))
	params := map[string]string{}
	for _, f := range p.Funcs {
		for i, a := range f.Arguments {
			params[fmt.Sprintf("$%s.%d.value", f.Name, i)] = a.Name
		}
	}
	for _, f := range p.Funcs {
		fr, c := slots[f.Name], selected[f.Name]
		info := Convention{Result: "void"}
		for _, irq := range p.Interrupts {
			if irq == f.Name {
				info.Result = "interrupt"
			}
		}
		args := f.Arguments
		if len(args) == 0 && len(f.Params) > 0 {
			for j := range f.Params {
				args = append(args, ir.Argument{Name: fmt.Sprintf("arg%d", j+1), Slot: j})
			}
		}
		for _, a := range args {
			if a.Constant || a.Base != "" {
				info.Specialized = true
			}
			if a.Constant && a.Base == "" {
				info.Arguments = append(info.Arguments, fmt.Sprintf("%s = 0x%X", a.Name, a.Value))
				continue
			}
			var loc string
			j := a.Slot
			switch {
			case a.Constant:
				loc = fmt.Sprintf("const 0x%X", a.Value)
			case j < 0 && a.Base == "":
				loc = "unused"
			case j < 0:
				loc = "fixed base"
			case borrowed[f.Name][j]:
				loc = "caller frame"
			default:
				t := f.Params[j]
				start := fr.params[j]
				if t.IsByte() && j < registerArgs {
					start = argReg(j)
				}
				data := make([]int, t.Width())
				for k := range data {
					v := start + k
					if r, ok := fr.incoming[v]; ok {
						v = r
					}
					if c.input == j+1 && c.lane == k {
						v = acc
					}
					data[k] = v
				}
				loc = lanes(data)
			}
			if a.Base != "" {
				raw := strings.TrimPrefix(a.Base, "&")
				binding := PointerArgument{Index: len(info.Arguments), Name: a.Name, Base: raw}
				if j >= 0 {
					binding.OffsetLocation = loc
					if !a.Constant {
						binding.OffsetBytes = f.Params[j].Width()
					}
				}
				info.Pointers = append(info.Pointers, binding)
				base := params[raw]
				if base == "" {
					base = sourceName(raw, nil)
				}
				if base == "" {
					base = raw
				}
				if strings.HasPrefix(raw, "@") || strings.HasPrefix(raw, "static.") {
					prefix := strings.TrimSuffix(raw, "."+base)
					if j := strings.LastIndexByte(prefix, '.'); j > 0 {
						owner := strings.TrimPrefix(strings.TrimPrefix(prefix[:j], "@"), "static.")
						base = sourceName(owner, nil) + "::" + base
					}
				}
				if j < 0 {
					loc = "&" + base
				} else {
					loc = base + " + " + loc
				}
			}
			info.Arguments = append(info.Arguments, a.Name+" → "+loc)
		}
		if n := f.Ret.Width(); n > 0 {
			data := make([]int, n)
			for k := range data {
				data[k] = resultReg(f.Ret) + k
				if c.output == k+1 {
					data[k] = acc
				}
			}
			info.Result = lanes(data)
		}
		out[f.Name] = info
	}
	return out
}

func lanes(data []int) string {
	label := func(v int) string {
		if v == acc {
			return "A"
		}
		if v < 8 {
			return fmt.Sprintf("R%d", v)
		}
		return fmt.Sprintf("0x%02X", v)
	}
	var parts []string
	for len(data) > 0 {
		n := 1
		for n < len(data) && data[n] == data[n-1]+1 && data[n] != 8 {
			n++
		}
		text := label(data[0])
		if n > 1 {
			text += "–" + label(data[n-1])
		}
		parts = append(parts, text)
		data = data[n:]
	}
	return strings.Join(parts, ", ")
}
