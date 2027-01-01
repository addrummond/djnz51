package mcs51

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// Linked CODE tables are opaque DB runs. Vector packing uses lengths,
// and the caller keys folded lookup results separately. Literal merging has already
// happened, so the key includes its effects on names and references.
func linkedKey(project digest, p *ir.Program) digest {
	q := *p
	// Publications are refreshed from this evaluation even on reuse.
	q.Metadata = nil
	q.Tables = slices.Clone(p.Tables)
	for i, t := range q.Tables {
		q.Tables[i].Data = make([]byte, len(t.Data))
	}
	h := sha256.New()
	h.Write([]byte("linked program"))
	h.Write(project[:])
	enc := json.NewEncoder(h)
	// A change to the surviving copy must invalidate a merged pair even
	// when the eliminated copy is unchanged and has no span to patch.
	if enc.Encode(p.TableAliases()) != nil || enc.Encode(q) != nil || q.Listing && (enc.Encode(q.SlotFolds) != nil || enc.Encode(q.RemovedTests) != nil || enc.Encode(q.Unreachable) != nil) {
		return digest{}
	}
	return digest(h.Sum(nil))
}

// Keep a reference to the exact build and verify its table spans before
// replacing bytes. A missing image or unexpected row requires a full build.
type linkedTemplate struct {
	Traces       []ir.LoopTrace     `json:",omitempty"`
	Marks        []*ir.Optimization `json:",omitempty"`
	RowMarks     map[int]int        `json:",omitempty"`
	Unreachable  []int              `json:",omitempty"`
	SlotFolds    []ir.SlotFold      `json:",omitempty"`
	RemovedTests []ir.RemovedTest   `json:",omitempty"`
	Image        digest
	Tables       []ir.Table
	Rows         []int
	Shared       map[int][]int `json:",omitempty"`
}

func (c buildCache) reuseLinked(key digest, tables []ir.Table, lines []int, src *linkedTemplate) (Output, bool) {
	var out Output
	if key == (digest{}) || !c.read(key, src) || len(src.Rows) == 0 || len(src.Tables) != len(tables) || !c.read(src.Image, &out) || out.CheckFlash() != nil {
		return Output{}, false
	}
	type span struct {
		at       int
		old, new []byte
	}
	spans := make([]span, 0, len(tables))
	for i, t := range tables {
		old := src.Tables[i]
		if _, fixed := out.Map.FixedCode[t.Name]; fixed && old.Name == t.Name && len(old.Data) == len(t.Data) {
			continue
		}
		at, ok := out.Map.Code[t.Name]
		// Evaluation can consume all uses of a table, leaving no
		// span in the selected image. Only skip an unchanged table.
		if !ok && old.Name == t.Name && bytes.Equal(old.Data, t.Data) {
			continue
		}
		if !ok || old.Name != t.Name || len(old.Data) != len(t.Data) || len(t.Data) == 0 || at < 0 || at > out.Map.Device().FlashBytes-len(t.Data) {
			return Output{}, false
		}
		spans = append(spans, span{at, old.Data, t.Data})
	}
	slices.SortFunc(spans, func(a, b span) int { return a.at - b.at })
	var listing strings.Builder
	rest := out.Listing
	end := 0
	for _, s := range spans {
		if s.at < end {
			return Output{}, false
		}
		end = s.at + len(s.old)
		var rows strings.Builder
		for i, b := range s.old {
			addr := uint32(s.at + i)
			if got, ok := out.Image[addr]; !ok || got != b {
				return Output{}, false
			}
			writeRow(&rows, node{op: opDB, args: []int{int(b)}}, int(addr), s.old[i:i+1])
		}
		before, after, ok := strings.Cut(rest, rows.String())
		if !ok || before != "" && !strings.HasSuffix(before, "\n") {
			return Output{}, false
		}
		listing.WriteString(before)
		for i, b := range s.new {
			out.Image[uint32(s.at+i)] = b
			writeRow(&listing, node{op: opDB, args: []int{int(b)}}, s.at+i, s.new[i:i+1])
		}
		rest = after
	}
	listing.WriteString(rest)
	out.Listing = listing.String()
	if !src.resolve(&out, lines) {
		return Output{}, false
	}
	return out, true
}
