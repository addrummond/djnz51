package ir

import (
	"strings"
	"testing"
)

func TestHotLinkage(t *testing.T) {
	const caller = `
		[[djnz51::hot]] extern int scale(int);
		int scale(int);
		static int helper(void) { return 3; }
		void main(void) { scale(helper()); }
	`
	const definition = `
		[[djnz51::hot]] static int helper(void) { return 2; }
		int scale(int x) { return x * helper(); }
	`
	a := Unit{"caller.c", []byte(caller)}
	b := Unit{"definition.c", []byte(definition)}
	for _, units := range [][]Unit{{a, b}, {b, a}} {
		p, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Funcs) != 4 {
			t.Fatal(p.Funcs)
		}
		for _, f := range p.Funcs {
			if (f.Hot != 0) != (f.File == "definition.c") {
				t.Errorf("%s in %s hot = %v", f.Name, f.File, f.Hot)
			}
		}
	}
}

func TestHotSpecialization(t *testing.T) {
	p := mustParseIR(t, `
		unsigned char a[2], b[2];
		unsigned char read(unsigned char *p, unsigned int n) { return p[n]; }
		[[ djnz51 :: hot ]] unsigned char read(unsigned char *, unsigned int);
		void main(void) { read(a, 1); read(b, 1); }
	`)
	p, _ = p.FoldConstants()
	p = p.BindArguments()
	if len(p.Funcs) != 3 {
		t.Fatal(p.Funcs)
	}
	for _, f := range p.Funcs {
		if (f.Hot != 0) != strings.HasPrefix(f.Name, "read") {
			t.Errorf("%s hot = %v", f.Name, f.Hot)
		}
	}
}

func TestHotDiagnostics(t *testing.T) {
	for _, tc := range []struct{ source, message string }{
		{"[[djnz51::hot]] int data;", "requires a function"},
		{"void f(void) { [[djnz51::hot]] int x; }", "file-scope declarations"},
		{"[[djnz51::cold]] void f(void);", "expected djnz51 attribute"},
		{"[[djnz51::hot(4)]] void f(void);", "hot requires"},
		{"[[djnz51::hot]", "expected djnz51 attribute"},
		{"[[djnz51::hot]] [[djnz51::hot]] void f(void);", "only one"},
		{"[[djnz51::hot]] int f(int); void f(void) {}", "conflicting"},
	} {
		err := CheckUnit(Unit{"hot.c", []byte(tc.source)})
		if err == nil || !strings.Contains(err.Error(), tc.message) || !strings.HasPrefix(err.Error(), "hot.c:1:") {
			t.Errorf("%q: got %v, want %q", tc.source, err, tc.message)
		}
	}
}

func TestSpeedLevels(t *testing.T) {
	a := Unit{"a.c", []byte(`[[djnz51::hot(1)]] void run(void); [[djnz51::hot]] void main(void){run();}`)}
	b := Unit{"b.c", []byte(`[[djnz51::hot(1+2)]] void run(void){}`)}
	for _, units := range [][]Unit{{a, b}, {b, a}} {
		p, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Funcs {
			if f.Hot != map[string]int{"main": 2, "run": 3}[f.Name] {
				t.Fatal(f.Name, f.Hot)
			}
		}
	}
	for _, n := range []string{"0", "-1", "4", "x", ""} {
		if _, err := Parse([]byte("int x;[[djnz51::hot(" + n + ")]] void main(){}")); err == nil {
			t.Fatalf("accepted level %q", n)
		}
	}
}

func TestSpeedLoopSafety(t *testing.T) {
	for _, loop := range []string{
		"for(volatile unsigned char i=0;i<4;++i){x+=i;}",
		"for(unsigned char i=0;i<4;++i){x+=i++;}",
		"for(unsigned char i=0;i<4;++i){if(x) break;x+=i;}",
		"for(unsigned char i=0;i<4;++i){bump(&i);}",
		"for(unsigned char i=0;i<256;++i){x+=i;}",
		"for(unsigned char i=0;i<4;++i){__asm__(\"NOP\");}",
	} {
		p := mustParseIR(t, "volatile unsigned char x;void bump(unsigned char *p){++*p;} [[djnz51::hot(3)]] void main(){"+loop+"}")
		for _, e := range p.SpeedSites() {
			if e.Kind == "loop" {
				t.Fatal(loop)
			}
		}
	}
}

func TestStatementSpeedLevels(t *testing.T) {
	p := mustParseIR(t, `volatile unsigned int v; void main(void){
 v=1;
 [[djnz51::hot(2,8+8)]] {
   v=2;
   [[djnz51::hot(1,0)]] do { v=3; } while(v);
   v=4;
 }
 v=5;
 }`)
	var stores []*SpeedRegion
	for _, i := range p.Funcs[0].Code {
		if i.Op == OpStore {
			stores = append(stores, i.Region)
		}
	}
	if len(stores) != 5 || stores[0] != nil || stores[4] != nil || stores[1] != stores[3] || stores[1].Level != 2 || stores[1].Budget != 16 || stores[2].Level != 1 || stores[2].Budget != 0 {
		t.Fatal(stores)
	}
	for _, args := range []string{"()", "(0)", "(4)", "(2,-1)", "(2,65537UL)", "(2,1,0)", "(2,v)"} {
		if _, err := Parse([]byte("volatile int v;void main(){[[djnz51::hot" + args + "]]while(v);}")); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestHotShiftChoices(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want int
	}{
		{"x << 1", 0}, {"x << 2", 1}, {"x >> 1", 1}, {"x << n", 1},
	} {
		for _, region := range []bool{false, true} {
			fn, block := "[[djnz51::hot(1)]]", ""
			if region {
				fn, block = block, fn
			}
			p := mustParseIR(t, "volatile unsigned int x; volatile unsigned char n,y; "+fn+" void main(void){"+block+" { y="+tc.expr+"; }}")
			sites := p.SpeedSites()
			if region {
				sites = p.RegionSites()
			}
			if len(sites) != tc.want {
				t.Errorf("%s region=%v got %v, want %d choices", tc.expr, region, sites, tc.want)
			}
		}
	}
}
