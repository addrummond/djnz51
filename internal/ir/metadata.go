package ir

import (
	"fmt"
	"slices"
	"strconv"
)

type MetadataLabel struct{ Schema, Field string }
type checkedMetadata struct {
	label  MetadataLabel
	values [3]*checkedExpr
}

type MetadataSource struct {
	File string
	Line int
}

// Decimal strings preserve the full integer range in offline JavaScript.
type MetadataFact struct {
	MetadataLabel
	Group, Item, Value string
	Width              int
	Signed             bool
	Sources            []MetadataSource
}

func metadataOperand(x *checkedExpr) bool {
	if x == nil {
		return true
	}
	if len(x.effects) != 0 || x.place != nil && x.place.volatileSlot || x.ctype != nil && x.ctype.qualifiers.volatile() {
		return false
	}
	switch x.kind {
	case exAssign, exUpdate, exPostUpdate, exCall, exAtomic, exVAArg, exCheckedInteger, exAssert, exNop, exHalt, exIRQSave, exIRQRestore, exParity, exTestAndClear, exCompound:
		return false
	}
	return metadataOperand(x.left) && metadataOperand(x.right) && metadataOperand(x.third)
}

func (e *evaluator) location(f *Func, i Inst) MetadataSource {
	line := i.Line
	if line > 0 && line < len(e.result.SourceLines) {
		line = e.result.SourceLines[line]
	}
	file := i.Origin
	if file == "" {
		file = f.SourceFile(line)
	}
	return MetadataSource{file, line}
}

func (e *evaluator) publish(f *Func, i Inst, vals []evalValue) bool {
	var v [3]string
	for k, id := range i.Args {
		x := vals[id]
		if !x.known || x.base != "" {
			e.reason = "unresolved compile-time metadata"
			return false
		}
		typ := f.Temps[id]
		if typ.Signed() {
			v[k] = strconv.FormatInt(signedValue(x.bits, typ), 10)
		} else {
			v[k] = strconv.FormatUint(x.bits, 10)
		}
	}
	t := f.Temps[i.Args[2]]
	loc := e.location(f, i)
	sources := []MetadataSource{loc}
	if origin := vals[i.Args[2]].origin; origin != nil {
		sources = append(sources, *origin)
	}
	if e.caller.Line > 0 && e.caller != loc {
		sources = append(sources, e.caller)
	}
	e.pending = append(e.pending, MetadataFact{
		MetadataLabel: *i.Label(), Group: v[0], Item: v[1], Value: v[2],
		Width: 8 * t.Width(), Signed: t.Signed(), Sources: sources,
	})
	return true
}

// Commit only successful rewrites whose owners survived reachability.
// Program order keeps source references deterministic across builds.
func (q *Program) mergeMetadata(facts map[string][]MetadataFact) error {
	seen := map[[4]string]int{}
	for _, f := range q.Funcs {
		for _, v := range facts[f.Name] {
			key := [4]string{v.Schema, v.Group, v.Item, v.Field}
			if j, ok := seen[key]; ok {
				prev := &q.Metadata[j]
				if prev.Value != v.Value || prev.Width != v.Width || prev.Signed != v.Signed {
					a, b := prev.Sources[len(prev.Sources)-1], v.Sources[len(v.Sources)-1]
					return fmt.Errorf("%s:%d: conflicting metadata %q (%s, %s) %q, first published at %s:%d", b.File, b.Line, v.Schema, v.Group, v.Item, v.Field, a.File, a.Line)
				}
				for _, loc := range v.Sources {
					if !slices.Contains(prev.Sources, loc) {
						prev.Sources = append(prev.Sources, loc)
					}
				}
			} else {
				seen[key] = len(q.Metadata)
				q.Metadata = append(q.Metadata, v)
			}
		}
	}
	return nil
}

// Retain the origin of a direct scalar initializer. Computed values
// fall back to their caller instead of guessing a source expression.
func (p *frontend) recordInitializer(name string, offset int, w initWrite) {
	key := evalCell{name, offset}
	if w.kind != sourceValue {
		delete(p.module.initializers, key)
		return
	}
	if p.module.initializers == nil {
		p.module.initializers = map[evalCell]*MetadataSource{}
	}
	p.module.initializers[key] = &MetadataSource{w.at.File, w.at.Line}
}

func (e *evaluator) tableNumber(name string, data []byte, offset, width int) evalValue {
	v := number(tableValue(data, offset, width))
	if e.result != nil {
		v.origin = e.result.initializers[evalCell{name, offset}]
	}
	return v
}
