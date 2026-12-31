package listing

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestListingModelBatches(t *testing.T) {
	const fragment = "</script><script>\"&\\\n\u2028\u2029"
	r := report{Name: fragment, Files: [][]string{{fragment}}}
	for _, n := range []int{-1, 0, 1, 31, 32, 33, 63, 64, 65, 129} {
		if n >= 0 {
			r.Rows = make([]instruction, n)
			for i := range r.Rows {
				r.Rows[i] = instruction{PC: i, Op: fragment, Expansion: []instruction{{Others: []location{{Origin: fragment}}}}}
			}
		}
		want, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err = writeModel(&buf, r); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf.Bytes(), want) || strings.ContainsAny(buf.String(), "<>&\u2028\u2029") {
			t.Fatalf("unexpected JSON for %d rows", n)
		}
		// Check the embedded model as well, including the template actions
		// on either side of the stream.
		buf.Reset()
		if err = renderReport(&buf, r, true); err != nil {
			t.Fatal(err)
		}
		_, after, ok := bytes.Cut(buf.Bytes(), []byte("\nconst model="))
		if !ok || !bytes.HasPrefix(after, append(want, ';', '\n')) {
			t.Fatalf("model changed during rendering for %d rows", n)
		}
	}
}

type failModelWriter int

func (w *failModelWriter) Write(p []byte) (int, error) {
	if *w == 0 {
		return 0, io.ErrClosedPipe
	}
	*w--
	return len(p), nil
}

func TestListingModelWriteFailure(t *testing.T) {
	for i := range 4 {
		w := failModelWriter(i)
		if err := writeModel(&w, report{Rows: make([]instruction, 33)}); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("write %d: %v", i, err)
		}
	}
}

func BenchmarkListingModel(b *testing.B) {
	others := make([]location, 128)
	for i := range others {
		others[i] = location{File: i, Line: 10, Origin: "source"}
	}
	r := report{Rows: make([]instruction, 256)}
	for i := range r.Rows {
		r.Rows[i] = instruction{PC: i, Op: "ACALL", Expansion: []instruction{{Op: "MOV", Others: others}, {Op: "RET"}}}
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := writeModel(io.Discard, r); err != nil {
			b.Fatal(err)
		}
	}
}
