package ir

// Unnamed structs and unions have distinct identities inside one unit.
// Across units their members determine compatibility. Keep the layouts
// behind generated tags too, since pointer members store only a tag.
type anonymousRecords map[string]anonymousRecord
type anonymousRecord struct {
	unit   string
	fields []field
}

func (r anonymousRecords) sameTag(a, b string) bool {
	if a == b {
		return true
	}
	x, ok := r[a]
	y, found := r[b]
	return ok && found && x.unit != y.unit && r.sameFields(x.fields, y.fields)
}

func (r anonymousRecords) sameFields(a, b []field) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] {
		return true
	}
	x, y := a[0].layout, b[0].layout
	if x == nil || y == nil {
		return x == y && a[0].union == b[0].union
	}
	if x.union != y.union || len(x.members) != len(y.members) {
		return false
	}
	for k, m := range x.members {
		n := y.members[k]
		if m.name != n.name || m.anonymous != n.anonymous || m.padding != n.padding || m.flexible != n.flexible || a[m.first].bits.width != b[n.first].bits.width || !r.compatible(m.typ, n.typ) {
			return false
		}
	}
	return true
}

func (r anonymousRecords) matches(s, t structParam) bool {
	if s.tag != t.tag {
		return r.sameTag(s.tag, t.tag)
	}
	if incompleteFields(s.fields) || incompleteFields(t.fields) {
		return len(s.fields) > 0 && len(t.fields) > 0 && s.fields[0].union == t.fields[0].union
	}
	return r.sameFields(s.fields, t.fields)
}
