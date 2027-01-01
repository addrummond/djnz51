package ir

import (
	"slices"
	"testing"
)

func TestCountdownSafety(t *testing.T) {
	for _, loop := range []string{
		"for(int i=0;i<4;++i)x=i;",
		"int i;for(i=0;i<4;++i)x=1;x=i;",
		"for(volatile int i=0;i<4;++i)x=1;",
		"for(_Atomic int i=0;i<4;++i)x=1;",
		"for(int i=0;i<4;++i)bump(&i);",
		"for(int i=0;i<4;++i){x=1;if(x)++i;}",
		"for(int i=0;i<x;++i)x=1;",
		"for(unsigned char i=0;i<256;++i)x=1;",
		"for(int i=0;i<257;++i)x=1;",
		"int i=0;while(i--)x=1;",
		"int i=0;goto test;again:x=1;++i;test:if(i<0)goto again;",
		"int i;if(x)goto mid;for(i=0;i<4;++i){mid:x=1;}",
		"int i=0;top:if(i>=4)goto done;x=1;if(x)goto top;++i;goto top;done:;",
	} {
		p := mustParseIR(t, "volatile int x;void bump(int *p){++*p;} void main(void){"+loop+"}")
		if q, _ := p.Countdowns(); q != p {
			t.Errorf("unexpected rewrite of %s", loop)
		}
	}
}

func TestCountdownUnroll(t *testing.T) {
	for _, tc := range []struct {
		loop string
		want []uint64
	}{
		{"int i=3;while(i--)x=i;x=i;", []uint64{2, 1, 0, 65535}},
		{"int i=-2;again:x=i;i+=2;if(i<=2)goto again;x=i;", []uint64{65534, 0, 2, 4}},
		{"int i=1;goto check;again:x=i;++i;check:if(i<4)goto again;x=i;", []uint64{1, 2, 3, 4}},
	} {
		p := mustParseIR(t, "volatile int x; [[djnz51::hot(3)]] void main(void){"+tc.loop+"}")
		sites := p.SpeedSites()
		j := slices.IndexFunc(sites, func(s SpeedSite) bool { return s.Kind == "loop" })
		if j < 0 || sites[j].Trips != 3 {
			t.Fatalf("%s: %v", tc.loop, sites)
		}
		q, _ := p.ApplySpeed(sites[j])
		if q == nil {
			t.Fatal(tc.loop)
		}
		for _, prog := range []*Program{p, q} {
			m := newMachine(prog)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			var got []uint64
			for _, v := range m.trace {
				got = append(got, v.value)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: got %v want %v", tc.loop, got, tc.want)
			}
		}
	}
}

func TestCountdownMapping(t *testing.T) {
	p := mustParseIR(t, `volatile int x; void main(void){
  for(int i=0;i<2;++i){
   int j=3;
   while(j--){if(x==2)break;++x;}
  }
  x=9;
 }`)
	q, pcs := p.Countdowns()
	if q == p || len(pcs) != len(p.Funcs[0].Code) || !slices.IsSorted(pcs) {
		t.Fatal(pcs)
	}
	for _, prog := range []*Program{p, q} {
		if err := prog.Verify(); err != nil {
			t.Fatal(err)
		}
		m := newMachine(prog)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		var got []uint64
		for _, v := range m.trace {
			if v.write {
				got = append(got, v.value)
			}
		}
		if !slices.Equal(got, []uint64{1, 2, 9}) {
			t.Fatal(got)
		}
	}
}

func TestHotLoopReturns(t *testing.T) {
	const src = `volatile unsigned char stop, output;
	void main(void) {
		unsigned char i;
		[[djnz51::hot(3,64)]] for (i=2; i<18; i+=2) {
			if (i == stop) return;
			if (i == 8) continue;
			output = i;
		}
		output = i;
	}`
	p := mustParseIR(t, src).WithLoopCounts()
	p.Listing = true
	for _, kind := range []string{"loop", "loop pair"} {
		t.Run(kind, func(t *testing.T) {
			sites := p.RegionSites()
			idx := slices.IndexFunc(sites, func(e SpeedSite) bool { return e.Kind == kind })
			if idx < 0 || sites[idx].Trips != 8 {
				t.Fatalf("sites %v", sites)
			}
			q, _ := p.ApplySpeed(sites[idx])
			if q == nil {
				t.Fatal("expansion failed")
			}
			for stop := uint64(2); stop <= 18; stop += 2 {
				m := newMachine(q)
				m.mem["stop"] = stop
				if _, err := m.run("main"); err != nil {
					t.Fatal(err)
				}
				var want []access
				for i := uint64(2); i < 18; i += 2 {
					want = append(want, access{"stop", false, stop})
					if i == stop {
						break
					}
					if i != 8 {
						want = append(want, access{"output", true, i})
					}
				}
				if stop == 18 {
					want = append(want, access{"output", true, 18})
				}
				if !slices.Equal(m.trace, want) {
					t.Fatalf("stop %d: got %v want %v", stop, m.trace, want)
				}
			}
		})
	}
}

func TestLoopExpansionRequiresHotThree(t *testing.T) {
	for _, hint := range []string{"", "[[djnz51::hot]]", "[[djnz51::hot(1)]]", "[[djnz51::hot(2)]]"} {
		for _, stmt := range []bool{false, true} {
			fn, region := hint, ""
			if stmt {
				fn, region = region, fn
			}
			p := mustParseIR(t, "volatile int x;"+fn+" void main(void){"+region+" for(int i=0;i<8;++i){if(x)return;x=i;}}")
			for _, site := range append(p.SpeedSites(), p.RegionSites()...) {
				if site.Trips != 0 {
					t.Fatalf("%q: unexpected %v", hint, site)
				}
			}
			f := p.Funcs[0]
			for pc, v := range f.Code {
				if v.Op != OpJmp || v.Target >= pc {
					continue
				}
				for _, kind := range []string{"loop", "loop pair"} {
					if q, _ := p.ApplySpeed(SpeedSite{Function: f.Name, PC: pc, Trips: 8, Kind: kind}); q != nil {
						t.Fatalf("%q: accepted %s", hint, kind)
					}
				}
			}
		}
	}
}

func TestPairSafety(t *testing.T) {
	for _, loop := range []string{
		"for(i=0;i<7;++i)x=i;",
		"for(i=0;i<8;++i){if(x)break;x=i;}",
		"for(i=0;i<8;++i){if(x)++i;x=i;}",
		"for(i=0;i++<8;)x=i;",
		"for(i=0;i<8;++i){if(x)goto done;x=i;}",
	} {
		p := mustParseIR(t, "volatile int x; void main(void){int i; [[djnz51::hot(3,32)]] "+loop+" done:x=1;}")
		for _, s := range p.RegionSites() {
			if s.Kind == "loop pair" {
				t.Fatal(loop)
			}
		}
	}
}

func TestUnrollBitScan(t *testing.T) {
	for _, tc := range []struct {
		name, qualifier, extra string
		shifts                 int
	}{
		{"scan", "", "", 1},
		{"volatile", "volatile", "", 5},
		{"observe", "", "out=bits;", 5},
		{"skip", "", "if(i==1)continue;", 5},
		{"modify", "", "bits^=4;", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParseIR(t, "volatile unsigned char out; [[djnz51::hot(3)]] void main(void){"+tc.qualifier+` unsigned char bits=173;
				for(unsigned char i=0;i<5;++i){
					if(bits&1)out=i;
					`+tc.extra+`
					bits>>=1;
				}
				out=bits;
			}`)
			sites := p.SpeedSites()
			j := slices.IndexFunc(sites, func(s SpeedSite) bool { return s.Kind == "loop" })
			if j < 0 {
				t.Fatal(sites)
			}
			q, _ := p.ApplySpeed(sites[j])
			if q == nil {
				t.Fatal("failed to unroll")
			}
			shifts := 0
			for _, i := range q.Funcs[0].Code {
				if i.Op == OpShr {
					shifts++
				}
			}
			if shifts != tc.shifts {
				t.Fatalf("got %d shifts, want %d", shifts, tc.shifts)
			}
			trace := func(prog *Program) []uint64 {
				m := newMachine(prog)
				if _, err := m.run("main"); err != nil {
					t.Fatal(err)
				}
				var values []uint64
				for _, v := range m.trace {
					values = append(values, v.value)
				}
				return values
			}
			want := trace(p)
			if tc.name == "scan" {
				want = []uint64{0, 2, 3, 5}
			}
			if got := trace(q); !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestUnrollComparisonPolarity(t *testing.T) {
	for _, tc := range []struct {
		body   string
		invert bool
	}{
		{"", true},
		{"if(i==2)continue;", false},
		{"out=word;", false},
	} {
		p := mustParseIR(t, `volatile unsigned int out;
		[[djnz51::hot(3)]] void main(void){
			unsigned int word=0xA5;
			unsigned char x=4;
			for(unsigned char i=0;i<8;i++){
				`+tc.body+`
				word=(word<<1)|(x>=i);
			}
			out=word;
		}`)
		sites := p.SpeedSites()
		j := slices.IndexFunc(sites, func(s SpeedSite) bool { return s.Kind == "loop" })
		if j < 0 {
			t.Fatal(sites)
		}
		q, _ := p.ApplySpeed(sites[j])
		if q == nil {
			t.Fatal("failed to unroll")
		}
		if inverted := !slices.ContainsFunc(q.Funcs[0].Code, func(i Inst) bool { return i.Op == OpGe }); inverted != tc.invert {
			t.Errorf("%q: inverted = %v", tc.body, inverted)
		}
		run := func(p *Program) []uint64 {
			m := newMachine(p)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			var v []uint64
			for _, x := range m.trace {
				v = append(v, x.value)
			}
			return v
		}
		want := run(p)
		if tc.invert {
			want = []uint64{0xa5f8}
		}
		if got := run(q); !slices.Equal(got, want) {
			t.Fatalf("%q: %v, want %v", tc.body, got, want)
		}
	}
}
