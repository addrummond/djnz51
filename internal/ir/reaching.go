package ir

// ScalarStores finds the stores reaching a load of a private scalar.
// Callers must exclude volatile, addressable and overlapping objects.
// A search stops at the first store on each path, including back edges.
type ScalarStores struct {
	code       []Inst
	branches   map[int][]int
	seen       []int
	work       []int
	generation int
	budget     int
}

func (f *Func) ScalarStores() *ScalarStores {
	s := &ScalarStores{code: f.Code, branches: map[int][]int{}, seen: make([]int, len(f.Code)), budget: 32 * len(f.Code)}
	for pc, i := range f.Code {
		if i.Op == OpJz || i.Op == OpJmp {
			s.branches[i.Target] = append(s.branches[i.Target], pc)
		}
	}
	return s
}

// Reaching visits a superset of the possible definitions. False means
// a path reaches entry without a store or the search budget ran out.
func (s *ScalarStores) Reaching(load int, visit func(int)) bool {
	s.generation++
	s.work = append(s.work[:0], load)
	for len(s.work) > 0 {
		pc := s.work[len(s.work)-1]
		s.work = s.work[:len(s.work)-1]
		if s.seen[pc] == s.generation {
			continue
		}
		s.seen[pc] = s.generation
		s.budget--
		if s.budget < 0 {
			return false
		}
		i := s.code[pc]
		if i.Op == OpStore && i.Name == s.code[load].Name {
			visit(pc)
			continue
		}
		if pc == 0 {
			return false
		}
		s.work = append(s.work, s.branches[pc]...)
		if prev := s.code[pc-1].Op; prev != OpJmp && prev != OpRet {
			s.work = append(s.work, pc-1)
		}
	}
	return true
}

// TempDefinitions maps each used temporary to its defining instruction.
// Entries for slots left unused by IR simplification are unspecified.
func (f *Func) TempDefinitions() []int {
	def := make([]int, len(f.Temps))
	for pc, i := range f.Code {
		if i.definesTemp() {
			def[i.Dst] = pc
		}
	}
	return def
}
