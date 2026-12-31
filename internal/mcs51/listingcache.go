package mcs51

import (
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// Keep exact source annotations in the same atomic publication as the
// image. Ordinary image readers and linked-template replay decode only
// Output. A different preprocessed input must rebuild the annotations.
type cachedImage struct {
	Output
	Annotations *listingAnnotations `json:",omitempty"`
}

// Shadow the maps keyed by Origin for JSON. Rows annotated by the same
// optimization must regain the same pointer, as the HTML renderer uses
// identity to determine where each annotation begins.
type listingAnnotations struct {
	SourceListing
	Variables     []atOrigin[Variable]
	Elements      []atOrigin[Element]
	Optimizations []markedRows
	Runtime       *ir.Unit `json:",omitempty"`
}

type atOrigin[T any] struct {
	Origin Origin
	Values []T
}

type markedRows struct {
	Mark *ir.Optimization
	Rows []int
}

func flattenOrigins[T any](m map[Origin][]T) []atOrigin[T] {
	out := make([]atOrigin[T], 0, len(m))
	for k, v := range m {
		out = append(out, atOrigin[T]{k, v})
	}
	return out
}

func (c buildCache) writeImage(key digest, out Output, s *SourceListing, runtime *ir.Unit) {
	if s == nil {
		c.write(key, out)
		return
	}
	a := &listingAnnotations{SourceListing: *s, Runtime: runtime,
		Variables: flattenOrigins(s.Variables), Elements: flattenOrigins(s.Elements)}
	// Source buffers, comments, #line remaps and macro names come from
	// the current preprocessing pass, even on an exact image hit.
	a.Sources = nil
	ids := make(map[*ir.Optimization]int)
	for row, mark := range s.Optimizations {
		id, ok := ids[mark]
		if !ok {
			id = len(a.Optimizations)
			ids[mark] = id
			a.Optimizations = append(a.Optimizations, markedRows{Mark: mark})
		}
		a.Optimizations[id].Rows = append(a.Optimizations[id].Rows, row)
	}
	c.write(key, cachedImage{out, a})
}

func (a *listingAnnotations) restore(dst *SourceListing, listing string) bool {
	if a == nil || len(a.Rows) != strings.Count(listing, "\n") || len(a.RowHints) != len(a.Rows) {
		return false
	}
	s := a.SourceListing
	s.Sources = dst.Sources
	s.Variables = make(map[Origin][]Variable, len(a.Variables))
	for _, v := range a.Variables {
		s.Variables[v.Origin] = v.Values
	}
	s.Elements = make(map[Origin][]Element, len(a.Elements))
	for _, v := range a.Elements {
		s.Elements[v.Origin] = v.Values
	}
	s.Optimizations = make(map[int]*ir.Optimization)
	for _, m := range a.Optimizations {
		for _, row := range m.Rows {
			s.Optimizations[row] = m.Mark
		}
	}
	if a.Runtime != nil {
		s.generated(*a.Runtime)
	}
	*dst = s
	return true
}
