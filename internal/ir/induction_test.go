package ir

import (
	"slices"
	"testing"
)

func TestInductionValues(t *testing.T) {
	for _, loop := range []string{
		"for(int i=0;i<16;i++){if(i<20)a[2*i+1]=3*i+5;else x=77;}",
		"for(int i=0;i<16;i++){if(i>=16)break;x=5*i+2;}",
		"for(int i=0;i<16;i++){if(i<8)x=5*i;else x=200-i;}",
		"for(int i=-8;i<8;i++){if(i<0)continue;a[i+8]=i*19-6;}",
		"int i=16;while(i--){if(i&1)continue;a[i]=i*31-5;}x=i;",
		"int i=0;again:a[i]=i*9+5;x=a[i];if(++i<16)goto again;",
		"for(int i=0;i<16;i++){if(input)continue;x=a[i];a[i]=i*17+15;}",
		"int i;for(i=0;i<16;i++){a[i]=i*17;if(input)break;}x=i;",
		"for(int i=0;i<16;i++)x=(unsigned char)(250+i*3);",
		"for(int i=0;i<16;i++){x=i*7+5;if(input)x=5+i*7;}",
		"for(unsigned char i=24;i>4;i-=2){a[i]=3*i;x=a[i];}",
		"for(int i=0;i<16;i++){if(i>99)x=input;else x=(i<<2)+1;}",
	} {
		p := mustParseIR(t, "volatile unsigned char a[32],input; volatile int x; void main(){"+loop+"}")
		q, pcs := p.ReduceInduction()
		if q == p || len(pcs) != len(p.Funcs[0].Code) {
			t.Errorf("no reduction: %s", loop)
			continue
		}
		for _, prog := range []*Program{p, q} {
			if err := prog.Verify(); err != nil {
				t.Fatal(err)
			}
		}
		for _, input := range []uint64{0, 1} {
			var want []access
			for _, prog := range []*Program{p, q} {
				m := newMachine(prog)
				m.mem["input"] = input
				if _, err := m.run("main"); err != nil {
					t.Fatalf("%s: %v", loop, err)
				}
				if prog == p {
					want = m.trace
				} else if !slices.Equal(want, m.trace) {
					t.Errorf("%s: got %v want %v", loop, m.trace, want)
				}
			}
		}
	}
}

func TestUnrollBranches(t *testing.T) {
	for _, loop := range []string{
		"for(int i=0;i<5;i++){if(input)continue;x=i;} ",
		"int i=5;while(i--){if(input)continue;x=i;}x=i;",
		"for(int i=0;i<5;i++){if(i&1)x=i;else x=10+i;}",
		"int i=0;again:if(input)goto next;x=i;next:if(++i<5)goto again;",
	} {
		p := mustParseIR(t, "volatile int x,input;[[djnz51::hot(3)]] void main(){"+loop+"}")
		sites := p.SpeedSites()
		j := slices.IndexFunc(sites, func(s SpeedSite) bool { return s.Kind == "loop" })
		if j < 0 {
			t.Errorf("no site: %s", loop)
			continue
		}
		q, _ := p.ApplySpeed(sites[j])
		if q == nil {
			t.Fatal(loop)
		}
		for _, v := range []uint64{0, 1} {
			a, b := newMachine(p), newMachine(q)
			a.mem["input"], b.mem["input"] = v, v
			if _, err := a.run("main"); err != nil {
				t.Fatal(err)
			}
			if _, err := b.run("main"); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(a.trace, b.trace) {
				t.Errorf("%s: got %v want %v", loop, b.trace, a.trace)
			}
		}
	}
}

func TestLoopCounts(t *testing.T) {
	p := mustParseIR(t, `volatile int x; [[djnz51::hot(1)]] void main(){
 for(int i=0;i<300;i++)for(int j=0;j<7;j++)x=i+j;
 for(int i=0;i<10;i++){if(x)break;x=i;}
 for(int i=0;i<x;i++)x=i;
 }`)
	counted := p.WithLoopCounts()
	var counts []int
	for pc, i := range counted.Funcs[0].Code {
		if i.Trips > 0 {
			counts = append(counts, i.Trips)
			if p.Funcs[0].Code[pc].Trips != 0 {
				t.Fatal("modified original")
			}
		}
	}
	if !slices.Equal(counts, []int{7, 300}) {
		t.Fatal(counts)
	}
}

func TestLoopGuardFacts(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want int
	}{
		{"for(int i=0;i<n;i++){if(i<n)x=i;}", 1},
		{"for(int i=0;i<n;i++){if(i>=n)break;x=i;}", 1},
		{"if(n<30)for(int i=0;i<4;i++){if(30>n)x=i;}", 2},
		{"if(n<30)for(int i=0;i<4;i++){if(30>n)x=i;n++;}", 3},
		{"for(int i=0;i<n;i++){if(input)n=0;if(i<n)x=i;}", 2},
		{"for(int i=0;i<n;i++){if(input)i++;if(i<n)x=i;}", 2},
		{"for(int i=0;i<input;i++){if(i<input)x=i;}", 2},
	} {
		p := mustParseIR(t, "volatile int input,x; void main(){int n=input;"+tc.src+"}")
		q, err := p.PropagateBits()
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, i := range q.Funcs[0].Code {
			if i.Op == OpLt || i.Op == OpGe || i.Op == OpGt || i.Op == OpLe {
				count++
			}
		}
		if count != tc.want {
			t.Errorf("%s: got %d comparisons want %d", tc.src, count, tc.want)
		}
		for _, v := range []uint64{0, 1, 3, 29, 30, 65535} {
			a, b := newMachine(p), newMachine(q)
			a.mem["input"], b.mem["input"] = v, v
			if _, err := a.run("main"); err != nil {
				t.Fatal(err)
			}
			if _, err := b.run("main"); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(a.trace, b.trace) {
				t.Fatalf("%s [%d] got %v want %v", tc.src, v, b.trace, a.trace)
			}
		}
	}
}
