package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestIncrementalExclusions(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	// The last edit can reuse the MOV A round across a different register write.
	var last Output
	for step, asm := range []string{"SWAP A", "RL A", "INC A", "MOV A,#5", "MOV A,#6", "MOV R3,#5", "MOV A,#7"} {
		src := fmt.Sprintf(`volatile unsigned char sink;
 void a(void){sink=1;} void b(void){sink=2;}
 void c(void){sink=3;} void d(void){sink=4;}
 void main(void){a();b(); __asm__("%s"); c();d();}`, asm)
		units := []ir.Unit{{Name: "x.c", Source: []byte(src)}}
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if step > 0 && maps.Equal(last.Image, got.Image) {
			t.Fatal("edit did not affect linked bytes")
		}
		if skipped := stats.roundSkips.Load(); (skipped > 0) != (step == 1 || step == 2 || step == 4 || step == 6) {
			t.Fatalf("%s skipped %d", asm, skipped)
		}
		last = got
	}
}

func TestNearExclusion(t *testing.T) {
	sizes := []int{99, 102, 102, 100, 0}
	if nearExclusion(sizes, 3, 100) != 1 || nearExclusion(sizes, 3, 99) != 0 || nearExclusion(sizes, 0, 99) != 0 || nearExclusion(sizes, -1, 98) != 0 {
		t.Fatal("expected the first tied exclusion within two bytes of a winning helper")
	}
}

func TestCachedRunnerUp(t *testing.T) {
	parse := func(src string) *ir.Program {
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	large := parse("volatile unsigned char x; void main(void){x=1;x=2;x=3;}")
	small := parse("volatile unsigned char x; void main(void){x=1;}")
	variant := func(name string) (*ir.Program, []int) {
		if name == "" {
			return large, nil
		}
		return small, nil
	}
	names := []string{"", "a", "b", "c"}
	cache := map[digest]int{}
	for step := range 3 {
		m := &searchMemo{stats: NewBuildStats()}
		m.scores.previous = cache
		var runner inlineSurvey
		want, second, skips := 1, 2, int64(step*3)
		if step == 2 {
			// The same program and incumbent can have a different shortlist.
			runner.shortlist = []int{0, 2, 3}
			want, second, skips = 2, 3, 1
		}
		out, winner := m.searchRound(digest{1}, nil, names, variant, Output{}, false, false, nil, 3, &runner)
		if out.Image == nil || winner != want || runner.second != second || m.stats.roundSkips.Load() != skips {
			t.Fatalf("step %d winner %d runner %d skips %d", step, winner, runner.second, m.stats.roundSkips.Load())
		}
		for _, v := range m.scores.save() {
			cache[v.Key] = v.Value
		}
	}
}

func TestInlineSurveyGroups(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "main"}, {Name: "other"}}}
	names := []string{""}
	for i := 1; i <= 66; i++ {
		name := fmt.Sprintf("f%d", i)
		names = append(names, name)
		f := ir.Func{Name: name, Code: []ir.Inst{{Op: ir.OpConst, Value: uint64(i)}, {Op: ir.OpRet}}, Temps: []ir.Type{ir.Byte}}
		caller := 0
		switch i {
		case 18:
			caller = 1
		case 19:
			f.Code[0].Op = ir.OpCall
		case 20:
			f.Code[0].Op = ir.OpAsm
		case 21:
			f.Temps[0] = ir.Uint
		}
		p.Funcs[caller].Code = append(p.Funcs[caller].Code, ir.Inst{Op: ir.OpCall, Name: name})
		p.Funcs = append(p.Funcs, f)
	}
	var s inlineSurvey
	s.groupHelpers(p, names, DefaultInlineSeed)
	if len(s.sample) != 16 || len(s.deferred) != 50 {
		t.Fatalf("sample %v, deferred %v", s.sample, s.deferred)
	}
	for _, i := range []int{1, 18, 19, 20, 21, 66} {
		if !slices.Contains(s.sample, i) {
			t.Fatalf("missing %d in %v", i, s.sample)
		}
	}
}

func TestInlineSurveyPeriodicHelpers(t *testing.T) {
	// With 89 helpers, twelve equally spaced probes all hit phase zero
	// of an eight-helper cycle. Visit several phases across the caller.
	p := &ir.Program{Funcs: []ir.Func{{Name: "main"}}}
	names := []string{""}
	for i := range 89 {
		name := fmt.Sprintf("f%d", i)
		names = append(names, name)
		p.Funcs[0].Code = append(p.Funcs[0].Code, ir.Inst{Op: ir.OpCall, Name: name})
		p.Funcs = append(p.Funcs, ir.Func{Name: name, Code: []ir.Inst{
			{Op: ir.OpConst, Value: uint64(i % 8)}, {Op: ir.OpRet},
		}})
	}
	var before, after inlineSurvey
	before.groupHelpers(p, names, DefaultInlineSeed)
	if len(before.sample) != 12 || before.sample[0] != 1 || before.sample[11] != 89 {
		t.Fatal(before.sample)
	}
	phases := map[int]bool{}
	for i, idx := range before.sample[1:11] {
		if idx < 2+i*87/10 || idx >= 2+(i+1)*87/10 {
			t.Fatalf("probe %d outside interval %d", idx, i)
		}
		phases[(idx-1)%8] = true
	}
	if len(phases) < 4 {
		t.Fatalf("poor coverage of repeating helpers: %v", before.sample)
	}
	var custom inlineSurvey
	custom.groupHelpers(p, names, 0)
	if slices.Equal(before.sample, custom.sample) {
		t.Fatal("seed did not change helper choices")
	}
	p.Funcs[17].Code[0].Value++
	p.Funcs[35].Code[0].Line++
	after.groupHelpers(p, names, DefaultInlineSeed)
	if !slices.Equal(before.sample, after.sample) {
		t.Fatalf("unstable sample: %v vs %v", before.sample, after.sample)
	}
}

func TestInlineSurveyFallback(t *testing.T) {
	parse := func(body string) *ir.Program {
		p, err := ir.Parse([]byte("volatile unsigned char x;void main(void){" + body + "}"))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	small := parse("x=1;")
	medium := parse("x=1;x=2;")
	large := parse("x=1;x=2;x=3;x=4;")
	for _, tc := range []struct {
		name   string
		sample *ir.Program
		want   int
	}{
		{"clear", large, 0}, {"tie", medium, 1}, {"challenger", small, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			variant := func(name string) (*ir.Program, []int) {
				switch name {
				case "":
					return medium, nil
				case "later":
					return tc.sample, nil
				default:
					return small, nil
				}
			}
			s := inlineSurvey{sample: []int{2}, deferred: []int{1}}
			m := &searchMemo{stats: NewBuildStats(), slots: make(chan struct{}, 2)}
			out, got := m.inlineRound([]string{"", "earlier", "later"}, variant, Output{}, false, false, nil, 1, &s)
			if got != tc.want || out.Image == nil || (m.stats.roundSkips.Load() == 1) != (got == 0) {
				t.Fatalf("winner %d, want %d, skipped %d", got, tc.want, m.stats.roundSkips.Load())
			}
			if clearInlineWin([]int{out.size() + inlineSlack}, out) || clearInlineWin([]int{-1}, out) {
				t.Fatal("close or failed trial must trigger remaining tests")
			}
			out.Map.Target = out.Map.Device()
			out.Map.Target.FlashBytes = out.size() + 1
			if clearInlineWin([]int{0}, out) {
				t.Fatal("near-capacity image must trigger remaining tests")
			}
		})
	}
}

func TestAdaptiveInlining(t *testing.T) {
	var src strings.Builder
	src.WriteString("volatile unsigned char a,b; const unsigned char table[8]={1,2,3,4,5,6,7,8};")
	for i := range 72 {
		fmt.Fprintf(&src, "void f%d(void){unsigned char x=a+%d;if(x<123)x^=table[x&7];b=x+%d;}", i, i+17, i)
	}
	src.WriteString("void main(void){for(;;){")
	for i := range 72 {
		fmt.Fprintf(&src, "f%d();", i)
	}
	src.WriteString("}}")
	units := []ir.Unit{{Name: "family.c", Source: []byte(src.String())}}
	stats := NewBuildStats()
	got, err := (buildCache{}).measure(units, Options{Stats: stats})
	if err != nil {
		t.Fatal(err)
	}
	if stats.roundSkips.Load() == 0 {
		t.Fatal("expected similar helpers to be sampled")
	}
	p, err := ir.ParseUnitsWithInterrupts(units, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Compare both sampling paths against a full exclusion search.
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	broad := &searchMemo{stats: NewBuildStats()}
	want, err := broad.comparePrograms(p, q, false)
	if err != nil {
		t.Fatal(err)
	}
	if broad.stats.candidates.Load() < 72 || broad.stats.roundSkips.Load() != 0 {
		t.Fatal("expected full search")
	}
	want = broad.trySchedule(want, false)
	compareArtifacts(t, got, want)
	fallback := &searchMemo{stats: NewBuildStats(), sampleFallback: true}
	retry, err := fallback.comparePrograms(p, q, false)
	if err != nil {
		t.Fatal(err)
	}
	if fallback.stats.roundSkips.Load() == 0 {
		t.Fatal("fallback did not sample helpers")
	}
	compareArtifacts(t, fallback.trySchedule(retry, false), want)
}

func TestFollowUpSampling(t *testing.T) {
	// Without the fully inlined sentinel, index zero is an exclusion.
	p := &ir.Program{Funcs: []ir.Func{{Name: "main"}}}
	var names []string
	for i := range 64 {
		name := fmt.Sprintf("leaf%d", i)
		names = append(names, name)
		p.Funcs[0].Code = append(p.Funcs[0].Code, ir.Inst{Op: ir.OpCall, Name: name})
		p.Funcs = append(p.Funcs, ir.Func{Name: name, Code: []ir.Inst{{Op: ir.OpRet}}})
	}
	m := &searchMemo{stats: NewBuildStats(), slots: make(chan struct{}, 2)}
	s := m.sampleRound(p, names, nil, false)
	if s == nil || len(s.sample) != 12 || s.sample[0] != 0 || s.sample[11] != 63 || len(s.deferred) != 52 {
		t.Fatal("expected a sample covering both ends of the remaining helpers")
	}
	parse := func(count int) *ir.Program {
		q, err := ir.Parse([]byte("volatile unsigned char x;void main(void){" + strings.Repeat("x++;", count) + "}"))
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	small, medium, large := parse(1), parse(4), parse(8)
	incumbent, err := m.emitCandidate(medium, false, nil, nil, false, nil, 2*outlinePasses, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		first   *ir.Program
		winner  int
		skipped int64
	}{
		{large, -1, 52}, {medium, s.deferred[0], 0}, {small, 0, 0},
	} {
		variant := func(name string) (*ir.Program, []int) {
			switch name {
			case names[0]:
				return tc.first, nil
			case names[s.deferred[0]]:
				return small, nil
			default:
				return large, nil
			}
		}
		before := m.stats.roundSkips.Load()
		m.scores.previous = map[digest]int{}
		_, winner := m.searchRound(digest{1}, nil, names, variant, incumbent, false, false, nil, 4, s)
		if winner != tc.winner || m.stats.roundSkips.Load()-before != tc.skipped {
			t.Fatalf("winner %d, skipped %d", winner, m.stats.roundSkips.Load()-before)
		}
		if tc.skipped == 0 {
			continue
		}
		// Keep the occupied size and flash fit, but move a byte up to
		// the flash limit. The deferred improvement must now be tried.
		near := incumbent
		near.Image = maps.Clone(incumbent.Image)
		addr := slices.Min(slices.Collect(maps.Keys(near.Image)))
		near.Image[uint32(near.Map.Device().FlashBytes-1)] = near.Image[addr]
		delete(near.Image, addr)
		for _, v := range m.scores.save() {
			m.scores.previous[v.Key] = v.Value
		}
		_, winner = m.searchRound(digest{1}, nil, names, variant, near, false, false, nil, 4, s)
		if winner != s.deferred[0] {
			t.Fatalf("replayed a sampled decision too close to the flash limit, winner %d", winner)
		}
	}
}

func TestInlineShortlist(t *testing.T) {
	p := &ir.Program{}
	names := []string{""}
	add := func(code ...ir.Inst) {
		name := fmt.Sprintf("f%d", len(names))
		names = append(names, name)
		p.Funcs = append(p.Funcs, ir.Func{Name: name, Code: code})
	}
	ret := ir.Inst{Op: ir.OpRet}
	for range 20 {
		add(ir.Inst{Op: ir.OpStore}, ret)
	}
	add(ret, ret)
	add(ir.Inst{Op: ir.OpCall}, ret)
	add(ir.Inst{Op: ir.OpAsm}, ret)
	large := make([]ir.Inst, 32)
	large[31] = ret
	add(large...)
	best := Output{Image: make(map[uint32]byte)}
	best.Image[10] = 0
	m := new(searchMemo)
	s := m.screenInline(p, names, best, nil)
	if s == nil || len(s.shortlist) != 10 || s.shortlist[0] != 0 || !slices.Equal(s.shortlist[6:], []int{21, 22, 23, 24}) {
		t.Fatalf("unexpected shortlist %+v", s)
	}
	for j, i := range s.shortlist[1:6] {
		if (i-1)/4 != j {
			t.Fatalf("missing group %d in %v", j, s.shortlist)
		}
	}
	if !slices.Equal(m.screenInline(p, names, best, nil).shortlist, s.shortlist) {
		t.Fatal("unstable sample")
	}
	m.profile = &SpeedProfile{}
	if m.screenInline(p, names, best, nil) != nil {
		t.Fatal("screened a profile")
	}
	m.profile = nil
	best.Map.Target = best.Map.Device()
	best.Map.Target.FlashBytes = 10 + surveyWindow
	if m.screenInline(p, names, best, nil) != nil {
		t.Fatal("screened near flash limit")
	}
}
