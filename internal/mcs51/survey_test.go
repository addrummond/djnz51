package mcs51

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestStagedSearch(t *testing.T) {
	var src strings.Builder
	src.WriteString("volatile unsigned char sink;")
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&src, "void f%d(void){sink=%d;}", i, i)
	}
	src.WriteString("void main(void){")
	src.WriteString(strings.Repeat("__djnz51_nop();", 2048))
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&src, "f%d();", i)
	}
	src.WriteString("}")
	p, err := ir.Parse([]byte(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !stageSearch(p) {
		t.Fatal("expected staged search")
	}
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8sb10f8g")
	m := &searchMemo{target: dev, stats: NewBuildStats(), listing: true}
	got, err := m.measureEvaluated(p, q, false)
	if err != nil || got.finalist != nil || !fitsFlash(got) {
		t.Fatalf("staged result: %v", err)
	}
	broad := &searchMemo{target: dev, listing: true}
	want, err := broad.comparePrograms(p, q, false)
	if err != nil {
		t.Fatal(err)
	}
	want = broad.trySchedule(want, false)
	if !reflect.DeepEqual(got.Image, want.Image) || !reflect.DeepEqual(got.Map, want.Map) {
		t.Fatal("staged image or map differs from full search")
	}
	dev.FlashBytes = 16
	tiny := &searchMemo{target: dev, stats: NewBuildStats(), listing: true}
	overflow, err := tiny.measureEvaluated(p, q, false)
	if err != nil || fitsFlash(overflow) || overflow.Image == nil || tiny.stats.candidates.Load() <= m.stats.candidates.Load() {
		t.Fatalf("missing overflow retry: %v", err)
	}
	p.Funcs[0].Hot = 1
	if stageSearch(p) {
		t.Fatal("speed-directed program staged")
	}
}

func surveyUnits(v int) []ir.Unit {
	var s strings.Builder
	s.WriteString("volatile unsigned char sink;")
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&s, "void f%d(void){sink=%d;}", i, i)
	}
	s.WriteString("void main(void){")
	s.WriteString(strings.Repeat("__djnz51_nop();", 2048))
	fmt.Fprintf(&s, "sink=%d;", v)
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&s, "f%d();", i)
	}
	s.WriteString("}")
	return []ir.Unit{{Name: "main.c", Source: []byte(s.String())}}
}

func TestIncrementalSurvey(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	c := buildCache{dir: t.TempDir()}
	for step, v := range []int{19, 20, 129, 0, 19} {
		units := surveyUnits(v)
		stats := NewBuildStats()
		var warm, fresh SourceListing
		got, err := c.measure(units, Options{Target: dev, Stats: stats, Listing: &warm})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{dir: t.TempDir()}).measure(units, Options{Target: dev, Listing: &fresh})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if got.probe != nil || !reflect.DeepEqual(warm, fresh) || !reflect.DeepEqual(got.Conventions, want.Conventions) {
			t.Fatalf("step %d: incomplete survey output", step)
		}
		if step == 1 && (stats.probes.Load() == 0 || stats.registerReuse.previous.Load() == 0) {
			t.Fatal("no survey reuse")
		}
	}
}

func TestProbeFlashOrder(t *testing.T) {
	good := Output{probe: &probe{size: 128}}
	bad := Output{probe: &probe{size: 120, overflow: true}}
	if compareImages(good, bad) >= 0 || compareImages(bad, good) <= 0 || candidateLimit(bad, 1, 0) != 0 || candidateLimit(good, 0, 1) != 129 {
		t.Fatal("survey must prefer a fitting image and preserve earlier ties")
	}
	if stackLimit(good) != 129 || stackLimit(bad) != 8192 {
		t.Fatal("stack cutoff discarded a tie or possible fit")
	}
	good.Map.Target = target.Profile{Name: "larger", FlashBytes: 16384}
	if stackLimit(good) != 16385 {
		t.Fatal("stack cutoff must account for both flash capacities")
	}
	var a Asm
	a.Label("main")
	a.Emit("RET")
	k, _ := a.probeKey(nil, Map{})
	changed, _ := a.probeKey(nil, Map{FixedCode: map[string]ir.CodeRange{"reserved": {Address: 42, Size: 1}}})
	if k == changed {
		t.Fatal("reserved code ranges affect fit")
	}
}

func TestIncrementalSurveyHistories(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	// Keep a conditional transfer near the relative range and a call
	// near a page boundary while changing the live helper set.
	source := func(n int) []ir.Unit {
		var b strings.Builder
		b.WriteString("volatile unsigned char sink, sample;")
		for j := 0; j < 17; j++ {
			fmt.Fprintf(&b, "void f%d(void){sink=sample+%d;}", j, j+1)
		}
		fmt.Fprintf(&b, "unsigned char data[%d];void main(void){", 8+n%5)
		fmt.Fprintf(&b, "data[sample&7]=%d; if(sample){%s}", n, strings.Repeat("__djnz51_nop();", 124+n%8))
		b.WriteString(strings.Repeat("__djnz51_nop();", 1850))
		for j := 0; j < 16+n%2; j++ {
			fmt.Fprintf(&b, "f%d();", j)
		}
		b.WriteString("sink=data[sample&7];}")
		return []ir.Unit{{Name: "edit.c", Source: []byte(b.String())}}
	}
	rng := rand.New(rand.NewSource(603))
	paths := [][]int{{1, 2, 1, 3}, {7, 6, 3}}
	for range 5 {
		paths[1] = append(paths[1], rng.Intn(254)+1)
	}
	for _, path := range paths {
		c := buildCache{dir: t.TempDir()}
		for _, n := range path {
			units := source(n)
			got, err := c.measure(units, Options{Target: dev})
			if err != nil {
				t.Fatalf("edit %d: %v", n, err)
			}
			want, err := (buildCache{dir: t.TempDir()}).measure(units, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, want)
		}
	}
}

func TestIncrementalSurveyOverflow(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	dev.FlashBytes = 100
	c := buildCache{dir: t.TempDir()}
	for _, v := range []int{42, 43} {
		units := surveyUnits(v)
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Target: dev, Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if got.CheckFlash() == nil || v == 43 && stats.probes.Load() == 0 {
			t.Fatal("missing overflow rejection or probe reuse")
		}
	}
}

func TestSurveyAlternate(t *testing.T) {
	candidate := func(size int) Output { return Output{finalist: &finalist{}, probe: &probe{size: size}} }
	best := candidate(7000)
	best.considerAlternate(best)
	best.considerAlternate(candidate(7033))
	overflow := candidate(7001)
	overflow.probe.overflow = true
	best.considerAlternate(overflow)
	if best.finalist.alternate != nil {
		t.Fatal("duplicate, distant or overflowing challenger")
	}
	best.considerAlternate(candidate(7032))
	first := candidate(7013)
	best.considerAlternate(first)
	best.considerAlternate(candidate(7013))
	if got := best.finalist.alternate; got == nil || got.finalist != first.finalist {
		t.Fatal("expected first of two tied challengers")
	}
}

func TestParallelSurveyFinalists(t *testing.T) {
	// Both variants have the same function names. Equal-sized stores must
	// retain the first image, even when the other search finishes first.
	program := func(body string) *ir.Program {
		t.Helper()
		p, err := ir.Parse([]byte("volatile unsigned char sink; void send(void){" + body + "} void main(void){send();}"))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first, tied, larger := program("sink=42;"), program("sink=43;"), program("sink=44; sink=45;")
	build := func(workers int, a, b *ir.Program) Output {
		t.Helper()
		m := &searchMemo{survey: true, listing: true, slots: make(chan struct{}, workers-1)}
		measure := func(p *ir.Program) Output {
			t.Helper()
			out, err := m.measureVariant(p, false, nil, nil)
			if err != nil || out.finalist == nil {
				t.Fatalf("missing finalist: %v", err)
			}
			return out
		}
		out := measure(a)
		if b != nil {
			out.considerAlternate(measure(b))
			if out.finalist.alternate == nil {
				t.Fatal("missing challenger")
			}
		}
		m.survey = false
		got := m.finishSurvey(out, false)
		if len(got.Image) == 0 || m.roots != nil {
			t.Fatal("incomplete search or retained roots")
		}
		return got
	}
	want := build(1, first, nil)
	for _, workers := range []int{1, 2, 4} {
		compareArtifacts(t, build(workers, first, tied), want)
		compareArtifacts(t, build(workers, larger, first), want)
	}
}

func TestStagedRegionBudget(t *testing.T) {
	for _, budget := range []int{0, 32} {
		units := surveyUnits(5)
		src := strings.Replace(string(units[0].Source), "void main(void){", fmt.Sprintf(`volatile unsigned int sample;
        void main(void){ [[djnz51::hot(2,%d)]] {sink=sample>>3;} `, budget), 1)
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if !stageSearch(p) || len(p.RegionSites()) < 2 {
			t.Fatal("expected staged region search")
		}
		memo := &searchMemo{stats: NewBuildStats()}
		out, err := memo.measureHot(p, false)
		if err != nil {
			t.Fatal(err)
		}
		// Only the baseline and the promising shift need full searches.
		if n := memo.stats.search.calls.Load(); n != 2 {
			t.Fatalf("got %d full searches, want 2", n)
		}
		r := out.Map.Speed
		if r == nil || r.ByteDelta > budget || r.Bytes != len(out.Image) || r.Bytes-r.DefaultBytes != r.ByteDelta {
			t.Fatalf("budget %d: %+v", budget, r)
		}
		if budget == 0 {
			if len(r.Changes) != 0 || r.DefaultScore != r.Score {
				t.Fatal(r)
			}
		} else if len(r.Changes) != 1 || r.Changes[0].Kind != "shift" || r.Score >= r.DefaultScore || r.ByteDelta <= 0 || r.Spent[r.Changes[0].Region] != r.ByteDelta {
			t.Fatal(r)
		}
	}
}

func TestMemoDemandInputs(t *testing.T) {
	p, err := ir.Parse([]byte("unsigned int x; unsigned char *ptr; volatile unsigned int y;void main(){ y=x/3; y=*ptr;}"))
	if err != nil {
		t.Fatal(err)
	}
	f := p.Funcs[0]
	pc := -1
	for i, inst := range f.Code {
		if inst.Op == ir.OpIndLoad {
			pc = i
		}
	}
	if pc < 0 {
		t.Fatal("missing dereference")
	}
	m := new(searchMemo)
	pl := m.selection(f, nil, nil)
	for _, limit := range []bound{255, 65535, 0, 255} {
		pl.bounds = map[string]bound{"x": limit}
		for _, mask := range []spaceMask{internalSpace, codeSpace, anySpace, externalSpace | wideExternal, internalSpace} {
			spaces := map[int]spaceMask{pc: mask}
			got, want := pl.byteDemand(f, spaces), pl.computeDemand(f, spaces)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("stale demand for limit %d and space %d", limit, mask)
			}
		}
	}
}

func TestSurveyStackBound(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char buf[119]; void main(){buf[0]=1;buf[1]=2;buf[2]=3;}"))
	if err != nil {
		t.Fatal(err)
	}
	full, err := (*searchMemo)(nil).emitStack(p, false, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	m := &searchMemo{survey: true, stats: NewBuildStats()}
	m.scores.previous = make(map[digest]int)
	m.upperFirst.Store(true)
	for i := range 2 {
		out, err := m.emitProgram(p, false, nil, nil)
		if err != nil || out.Map.StackBase < 128 || out.size() >= full.size() || m.stats.pruned.Load() == 0 {
			t.Fatalf("round %d: stack %d, size %d vs %d, pruned %d, %v", i, out.Map.StackBase, out.size(), full.size(), m.stats.pruned.Load(), err)
		}
		if i == 0 {
			m.stats = NewBuildStats()
		} else if m.stats.pages.calls.Load() != 0 {
			t.Fatal("expected reuse of both the upper score and lower bound")
		}
	}
	// A loss against the upper placement cannot answer an exact query.
	out, err := m.emitStack(p, false, nil, nil, false)
	if err != nil || out.size() != full.size() || out.Map.StackBase != 0 {
		t.Fatalf("unbounded lower stack: %d vs %d, %v", out.size(), full.size(), err)
	}
}

func TestSurveyStackEligibility(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char x; void main(){x=1;}"))
	if err != nil {
		t.Fatal(err)
	}
	m := &searchMemo{survey: true}
	out, err := m.tryStack(p, false, nil, nil, false, 1)
	if err != nil || canRaiseStack(out.Map) || out.size() <= 1 {
		t.Fatalf("unspilled lower stack must survive cutoff: size %d, %v", out.size(), err)
	}
}

func TestRegionSurveyReuse(t *testing.T) {
	// Distinct programs let the test change the order and membership of
	// the survey independently of which IR rewrites happen to fire.
	far, near, winner, newcomer := &ir.Program{}, &ir.Program{}, &ir.Program{}, &ir.Program{}
	variants := []programVariant{{"far", far}, {"near", near}, {"winner", winner}}
	m := &searchMemo{survey: true, regions: new(regionSurvey)}
	var calls atomic.Int32
	sizes := map[*ir.Program]int{far: 1129, near: 1128, winner: 1000, newcomer: 1010}
	run := func(want string, n int32) {
		t.Helper()
		calls.Store(0)
		best, err := m.compareVariants(variants, Output{}, Output{}, nil, func(p *ir.Program) (Output, error) {
			calls.Add(1)
			size := sizes[p]
			if size == 0 {
				return Output{}, errPlacement
			}
			return Output{probe: &probe{size: size, overflow: size > 8192}, finalist: &finalist{p: p}}, nil
		})
		if err != nil || best.finalist == nil || best.finalist.family != want || calls.Load() != n {
			t.Fatalf("got %+v, %v in %d probes, want %s in %d", best.finalist, err, calls.Load(), want, n)
		}
	}
	run("winner", 3)
	variants = []programVariant{{"new", newcomer}, {"far", far}, {"winner", winner}, {"near", near}}
	sizes[winner] = 1032
	run("new", 3)
	// A large shift, a flash overflow or failed placement must restore
	// the deferred contender, retaining input order on a tie.
	sizes[newcomer] = 1100
	sizes[winner], sizes[far] = 1033, 1033
	run("far", 4)
	sizes[newcomer], sizes[winner], sizes[near] = 8200, 8200, 8200
	run("far", 4)
	sizes[newcomer], sizes[winner], sizes[near] = 0, 0, 0
	run("far", 4)
}

func TestParallelLoopSurvey(t *testing.T) {
	p, err := ir.Parse([]byte(`volatile int x;
	void main(void){
		for(int i=0;i<16;i++) x=5*i+2;
		for(int j=0;j<5;j++) ++x;
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if q, _ := p.ReduceInduction(); q == p {
		t.Fatal("missing induction trial")
	}
	if q, _ := p.Countdowns(); q == p {
		t.Fatal("missing countdown trial")
	}
	build := func(workers int) Output {
		m := &searchMemo{survey: true, listing: true, slots: make(chan struct{}, workers-1)}
		out, err := m.measureVariant(p, false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		m.survey = false
		out = m.finishSearch(out, false)
		if len(out.Image) == 0 {
			t.Fatal("missing linked survey winner")
		}
		return out
	}
	want := build(1)
	for _, n := range []int{2, 4, 8} {
		compareArtifacts(t, build(n), want)
	}
}

func TestFamilyScreenFallback(t *testing.T) {
	a, b := new(ir.Program), new(ir.Program)
	variants := []programVariant{{"early", a}, {"late", b}}
	for _, size := range []int{100, 0, 8200} {
		m := &searchMemo{survey: true}
		var calls atomic.Int32
		out, err := m.compareVariants(variants, Output{}, Output{}, map[string]bool{"early": true}, func(p *ir.Program) (Output, error) {
			calls.Add(1)
			n := size
			if p == a {
				n = 99
			}
			if n == 0 {
				return Output{}, errPlacement
			}
			return Output{probe: &probe{size: n, overflow: n > 8192}, finalist: &finalist{p: p}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if size == 100 {
			if out.size() != 100 || calls.Load() != 1 {
				t.Fatal("expanded distant family")
			}
		} else if out.size() != 99 || calls.Load() != 2 {
			t.Fatal("missing full search after failure")
		}
	}
}

func TestReplayRegionWindow(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char x; void main(){x=1;}"))
	if err != nil {
		t.Fatal(err)
	}
	r := &regionSurvey{shortlist: []regionRewrite{{family: "evaluated", loops: originalLoop}}, families: []string{"evaluated"}}
	m := &searchMemo{survey: true, regions: r}
	ref, err := m.measurePointerSlots(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.size = ref.size() + surveyWindow
	variants := []programVariant{{"evaluated", p}}
	if out, ok := m.replayRegion(variants, false); !ok || !r.reduced || out.size() != ref.size() {
		t.Fatal("missing close replay")
	}
	if _, ok := m.replayRegion(append(variants, programVariant{"new", p}), false); ok {
		t.Fatal("ignored new rewrite")
	}
	r.size++
	if _, ok := m.replayRegion(variants, false); ok {
		t.Fatal("accepted distant replay")
	}
}

func TestRegionFinalistOrder(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char x;void main(void){x=1;}"))
	if err != nil {
		t.Fatal(err)
	}
	r := &regionSurvey{families: []string{"first", "second"}, shortlist: []regionRewrite{
		{family: "second", loops: originalLoop}, {family: "first", loops: originalLoop},
	}}
	variants := []programVariant{{"first", p}, {"second", p}}
	m := &searchMemo{survey: true, regions: r, slots: make(chan struct{}, 3)}
	ref, err := m.measurePointerSlots(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.size = ref.size()
	out, ok := m.replayRegion(variants, false)
	if !ok || out.finalist.family != "first" || out.finalist.alternate == nil || out.finalist.alternate.finalist.family != "second" {
		t.Fatal("tied finalists must retain family order")
	}
	r.shortlist[0].loops |= countdownLoop
	if _, ok := m.replayRegion(variants, false); ok {
		t.Fatal("missing loop rewrite must restore full search")
	}
}
