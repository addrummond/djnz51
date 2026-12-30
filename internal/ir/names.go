package ir

import "strings"

// Canonicalize linked names after internal linkage and specialization have
// chosen their final spellings. The pool lasts only for this program.
// Clone the first occurrence so a short name cannot retain a source buffer.
func (p *Program) internNames() {
	names := make(map[string]string)
	intern := func(s string) string {
		if s == "" {
			return ""
		}
		if name, found := names[s]; found {
			return name
		}
		name := strings.Clone(s)
		names[name] = name
		return name
	}
	storage := func(vars []Global, objects []Object) {
		for i := range vars {
			vars[i].Name = intern(vars[i].Name)
		}
		for i := range objects {
			o := &objects[i]
			o.Name = intern(o.Name)
			for j, name := range o.Members {
				o.Members[j] = intern(name)
			}
		}
	}
	storage(p.Globals, p.Objects)
	for i := range p.Tables {
		p.Tables[i].Name = intern(p.Tables[i].Name)
	}
	for i := range p.Funcs {
		f := &p.Funcs[i]
		f.Name = intern(f.Name)
		storage(f.Locals, f.Objects)
		for j := range f.Arguments {
			a := &f.Arguments[j]
			a.Name, a.Base = intern(a.Name), intern(a.Base)
		}
		for j := range f.Code {
			inst := &f.Code[j]
			inst.Name = intern(inst.Name)
			for k, base := range inst.Bases {
				inst.Bases[k] = intern(base)
			}
		}
	}
}
