package ir

import (
	"strings"
	"testing"
)

func sharingUnits(a, b string) []Unit {
	return []Unit{{Name: "a.c", Source: []byte(a)}, {Name: "b.c", Source: []byte(b)}}
}

func TestSharedState(t *testing.T) {
	const h = `
 inline volatile unsigned char total;
 extern volatile unsigned char total;
 inline const unsigned char steps[]={1,3,7};
 inline unsigned char tick(unsigned char i) {
    static unsigned char calls = 5;
    total += steps[i];
    return ++calls;
 }
 inline unsigned char tick(unsigned char);
 `
	p, err := ParseUnits(sharingUnits(h+`
 unsigned char other(void);
 unsigned char result;
 void main(void){result=tick(0); result+=other(); result+=total;}`,
		"static const unsigned char noise[]={5,7};\n"+h+`
 unsigned char other(void){return tick(1);}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Tables) != 1 || len(p.Globals) != 3 || len(p.Funcs) != 3 {
		t.Fatalf("unexpected storage %v %v %v", p.Tables, p.Globals, len(p.Funcs))
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 17 {
		t.Fatalf("state %v", m.mem)
	}
}

func TestSharedDiagnostics(t *testing.T) {
	const spec = "inline "
	for _, tt := range []struct{ a, b, want string }{
		{spec + "int x=1;", spec + "int x=2;", "initializer differs"},
		{spec + "const unsigned char x[]={1,2};", spec + "const unsigned char x[]={1,3};", "initializer differs"},
		{spec + "int f(void){return 1;}", spec + "int f(void){return 2;}", "inconsistent inline"},
		{"static int x;" + spec + "int f(void){return x;}", "static int x;" + spec + "int f(void){return x;}", "referenced storage"},
		{spec + "int f(void){static int x=1;return ++x;}", spec + "int f(void){static int x=2;return ++x;}", "initializer differs"},
		{spec + "int x;", "int x;", "duplicate definition"},
		{"int x;", spec + "int x;", "duplicate definition"},
		{spec + "int x;", spec + "unsigned x;", "conflicting declaration"},
		{"inline int t[];", "", "complete object"},
		{spec + "int x;" + spec + "int x;", "", "duplicate"},
	} {
		main := " void main(void){}"
		if strings.Contains(tt.a, "f(void)") {
			main = " void main(void){f();}"
		}
		_, err := ParseUnits(sharingUnits(tt.a+main, tt.b))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s / %s: expected %s, got %v", tt.a, tt.b, tt.want, err)
		}
	}
}

func TestAutomaticHeaderSharing(t *testing.T) {
	const h = `static const unsigned char table[]={1,3,7,9};
 static unsigned char leaf(unsigned char i){return table[i&3];}
 static unsigned char next(unsigned char i){return leaf(i)+1;}`
	p, err := ParseUnits(sharingUnits(h+`
 unsigned char other(unsigned char);
 volatile unsigned char input;
 unsigned char result; void main(void){result=next(input)+other(input+1);}`, h+`
 unsigned char other(unsigned char i){return next(i);}`))
	if err != nil {
		t.Fatal(err)
	}
	q := p.ShareDefinitions()
	if len(p.Tables) != 2 || len(p.Funcs) != 6 || len(q.Tables) != 1 || len(q.Funcs) != 4 {
		t.Fatalf("before %d/%d after %d/%d", len(p.Tables), len(p.Funcs), len(q.Tables), len(q.Funcs))
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	m := newMachine(q)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 6 {
		t.Fatal(m.mem)
	}
}

func TestPrivateStateSurvivesSharing(t *testing.T) {
	const h = `static unsigned char next(void){static unsigned char n;return ++n;}`
	p, err := ParseUnits(sharingUnits(h+`unsigned char other(void); unsigned char result; void main(void){result=next()+other();}`, h+`unsigned char other(void){return next();}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.ShareDefinitions() != p {
		t.Fatal("merged distinct counters")
	}
}

func TestSharedAddressIdentity(t *testing.T) {
	for _, storage := range []string{"static", "inline"} {
		h := storage + ` const unsigned char t[]={1,2}; ` + storage + ` unsigned char f(void){return 1;}`
		p, err := ParseUnits(sharingUnits(h+`
 const unsigned char *other(void);
 unsigned char same(unsigned char (*)(void));
 unsigned char result;
 void main(void){result=(t==other())+same(f);}`, h+`
 const unsigned char *other(void){return t;}
 unsigned char same(unsigned char (*g)(void)){return g==f;}`))
		if err != nil {
			t.Fatal(err)
		}
		q := p.ShareDefinitions()
		want := 2
		if storage == "static" {
			want = 0
		}
		if len(q.Tables) != 2-want/2 {
			t.Fatal(q.Tables)
		}
		m := newMachine(q)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		if int(m.mem["result"]) != want {
			t.Fatal(storage, m.mem)
		}
	}
}

func TestSharedConstantAndBindings(t *testing.T) {
	const h = `
 inline constexpr unsigned char size=4;
 inline constexpr unsigned char values[size]={2,4,6,8};
 inline const unsigned char *start=values;
 inline unsigned char read(unsigned char i){return start[i];}
 `
	p, err := ParseUnits(sharingUnits(`int x; int *px=&x;
 inline int unused(void){return 0;}`+h+`
 unsigned char other(void);unsigned char result;
 void main(void){result=read(3)+other();}`, h+`
 unsigned char other(void){return read(0);}`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 10 {
		t.Fatal(m.mem)
	}
}

func TestSharingInterruptOwners(t *testing.T) {
	p, err := ParseUnitsWithInterrupts(sharingUnits(`
 volatile unsigned char v;
 static unsigned char f(unsigned char i){return i+1;}
 void main(void){v=f(v);}`, `
 extern volatile unsigned char v;
 static unsigned char f(unsigned char i){return i+1;}
 void timer(void){v=f(v);}`), map[int]string{1: "timer"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ShareDefinitions() != p {
		t.Fatal("shared a frame between interrupt and foreground")
	}
}

func TestInlineLinkageAcrossUnits(t *testing.T) {
	const config = `typedef struct { unsigned char p, q; } Config;
	inline const Config config={1,4};
	inline unsigned char read_config(void){return config.q;}`
	const h = "static inline unsigned char local; inline unsigned char f(void), x, y=3;"
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{config + " unsigned char other(void); int result; void main(void){result=read_config()+other();}",
			config + " unsigned char other(void){return read_config();}", 8},
		{"inline int f(void){return 1;} int result; void main(void){result=f();}",
			"inline int f(void){return 6;} extern int f(void);", 6},
		{"inline int f(void){return 1;} int result; void main(void){result=4;}",
			"inline int f(void){return 2;}", 4},
		{h + " unsigned char result; void main(void){local=4; x=2; result=f()+local;}",
			h + " inline unsigned char f(void){return ++local+x+y;}", 10},
	} {
		for _, units := range [][]Unit{sharingUnits(tt.a, tt.b), sharingUnits(tt.b, tt.a)} {
			p, err := ParseUnits(units)
			if err != nil {
				t.Fatal(err)
			}
			m := newMachine(p)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if int(m.mem["result"]) != tt.want {
				t.Errorf("%s: %v, want %d", tt.a, m.mem, tt.want)
			}
		}
	}
}

func TestInlineSourceUses(t *testing.T) {
	const a = "inline int f(void){return 1;} "
	const b = "inline int f(void){return 2;} "
	for _, tt := range []struct {
		name, src string
		used      bool
	}{
		{"dead call", "void main(void){if(0) f();}", true},
		{"unused caller", "int g(void){return f();} void main(void){}", true},
		{"address", "int (*p)(void)=&f; void main(void){}", true},
		{"dead address", "void main(void){if(0){int (*p)(void)=f;}}", true},
		{"generic", "void main(void){(void)_Generic(1, int:1, default:f());}", true},
		{"vla", "void main(void){(void)sizeof(int[f()]);}", true},
		{"constant size", "void main(void){(void)sizeof(f());}", false},
		{"constant address size", "void main(void){(void)sizeof(&f);}", false},
		{"alignment", "void main(void){(void)_Alignof(int[f()]);}", false},
		{"local shadow", "void main(void){int f=1; f++;}", false},
		{"parameter shadow", "int g(int f){return f;} void main(void){}", false},
		{"prototype", "inline int f(void); void main(void){}", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, units := range [][]Unit{sharingUnits(a+tt.src, b), sharingUnits(b, a+tt.src)} {
				_, err := ParseUnits(units)
				if tt.used && (err == nil || !strings.Contains(err.Error(), "inconsistent inline")) || !tt.used && err != nil {
					t.Fatalf("used=%v, got %v", tt.used, err)
				}
			}
		})
	}
}

func TestInlineTokens(t *testing.T) {
	for _, tt := range []struct {
		name, a, b string
		match      bool
	}{
		{"parentheses", "inline int f(void){return 1;}", "inline int f(void){return (1);}", false},
		{"local name", "inline int f(void){int n=1;return n;}", "inline int f(void){int k=1;return k;}", false},
		{"parameter name", "inline int g(int a){return a;}", "inline int g(int b){return b;}", false},
		{"separator", "inline int f(void){return 10;}", "inline int f(void){return 1'0;}", false},
		{"variable", "inline int x=1;", "inline int x=(1);", false},
		{"grouped", "inline int a=1, x=1;", "inline int x=1;", true},
		{"trivia", "inline int f(void){return 1;}", "inline  int f (void) {\n return /* comment */ 1;}", true},
		{"external", "inline int f(void){return 1;}", "inline int f(void){return (2);} extern int f(void);", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			main := " void main(void){}"
			if strings.Contains(tt.a, "f(") {
				main = " void main(void){f();}"
			}
			if strings.Contains(tt.a, "g(") {
				main = " void main(void){g(1);}"
			}
			_, err := ParseUnits(sharingUnits(tt.a+main, tt.b))
			if tt.match && err != nil || !tt.match && (err == nil || !strings.Contains(err.Error(), "tokens differ")) {
				t.Fatalf("match=%v, got %v", tt.match, err)
			}
		})
	}
}
