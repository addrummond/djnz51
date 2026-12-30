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
