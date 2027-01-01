package ir

import "bytes"

func stdioName(name string) bool {
	return name == "putchar" || name == "getchar"
}

// Check the C types before lowering erases pointer and integer distinctions.
func (p *frontend) bindStdio(name string, d declaration) {
	integer := &sourceType{scalar: Int}
	valid := d.function && !d.variadic && d.ctype.element.compatible(integer)
	params := "void"
	if name == "putchar" {
		params = "int"
		valid = valid && len(d.params) == 1 && unqualifiedValue(d.formalType(0).ctype).compatible(integer)
	} else {
		valid = valid && len(d.params) == 0
	}
	if !valid || d.inlineOnly || d.name == "main" {
		p.fail(d.pos, "[[djnz51::%s]] requires an int function definition with parameters (%s) and storage", name, params)
		return
	}
	m := p.module
	if first, ok := m.stdio[name]; ok {
		p.fail(d.pos, "multiple [[djnz51::%s]] providers: %q conflicts with %q", name, d.pos.Text, first.pos.Text)
		p.errors.report(first.pos, "first %s provider defined here", name)
		return
	}
	if m.stdio == nil {
		m.stdio = map[string]declaration{}
	}
	m.stdio[name] = d
}

// Resolve both ordinary calls and the arms generated for indirect calls.
// Run before reachability and frame specialization so no wrapper survives.
func (m *checkedModule) redirectStdio(prog *Program) {
	if len(m.stdio) == 0 {
		return
	}
	for _, f := range prog.Funcs {
		for pc, i := range f.Code {
			if i.Op == OpCall {
				if provider, ok := m.stdio[i.Name]; ok {
					f.Code[pc].Name = provider.name
				}
			}
		}
	}
}

// Use only the bundled definitions. Keep the original argument list and
// calling convention, including default promotions and side effects.
func (p *frontend) specializeFormat(d declaration, name string, args []*checkedExpr) declaration {
	index := 0
	if name == "sprintf" {
		index = 1
	}
	if index >= len(args) || args[index].kind != exString {
		return d
	}
	format := args[index].stringArg
	if end := bytes.IndexByte(format, 0); end >= 0 {
		format = format[:end]
	}
	prefix := ""
	var compiled []byte
	if name == "printf" {
		compiled = fixedFormat(format)
	}
	switch {
	case compiled != nil:
		prefix = "__fixed_"
	case name == "printf" && hexFormat(format):
		prefix = "__hex_"
	case decimalFormat(format):
		prefix = "__decimal_"
	default:
		return d
	}
	key := p.private["<djnz51/djnz51/format.h>"].names[prefix+name]
	if alt, ok := p.decls[key]; ok && alt.function && alt.compatible(d) {
		if compiled != nil {
			args[index].stringArg = compiled
		}
		return alt
	}
	return d
}

func decimalFormat(s []byte) bool {
	for {
		i := bytes.IndexByte(s, '%')
		if i < 0 {
			return true
		}
		if i+1 >= len(s) || s[i+1] != 'd' && s[i+1] != 'i' && s[i+1] != 'u' {
			return false
		}
		s = s[i+2:]
	}
}

// hexFormat accepts hexadecimal int conversions with optional zero padding.
func hexFormat(s []byte) bool {
	found := false
	for {
		i := bytes.IndexByte(s, '%')
		if i < 0 {
			return found
		}
		s = s[i+1:]
		if len(s) > 0 && s[0] == '0' {
			width := 0
			for len(s) > 0 && s[0] >= '0' && s[0] <= '9' {
				width = width*10 + int(s[0]-'0')
				if width > 255 {
					return false
				}
				s = s[1:]
			}
		}
		if len(s) == 0 || s[0] != 'x' && s[0] != 'X' {
			return false
		}
		s = s[1:]
		found = true
	}
}

// Encode each fixed decimal directive as a percent byte followed by
// the precision, including zero. Only the private helper reads this table.
func fixedFormat(s []byte) []byte {
	var out []byte
	for {
		i := bytes.IndexByte(s, '%')
		if i < 0 {
			if out == nil {
				return nil
			}
			return append(out, s...)
		}
		out = append(out, s[:i+1]...)
		s = s[i+1:]
		// A width of one cannot introduce padding.
		if len(s) > 0 && s[0] == '1' {
			s = s[1:]
		}
		n := 6
		if len(s) > 0 && s[0] == '.' {
			s = s[1:]
			n = 0
			for len(s) > 0 && s[0] >= '0' && s[0] <= '9' {
				n = n*10 + int(s[0]-'0')
				if n > 255 {
					return nil
				}
				s = s[1:]
			}
		}
		if len(s) == 0 || s[0] != 'f' {
			return nil
		}
		out = append(out, byte(n))
		s = s[1:]
	}
}
