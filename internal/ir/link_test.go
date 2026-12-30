package ir

import (
	"strings"
	"testing"
)

func pair(first, second string) []Unit {
	return []Unit{{"first.c", []byte(first)}, {"second.c", []byte(second)}}
}

func TestLinkage(t *testing.T) {
	p, err := ParseUnits(pair(`
		unsigned char shared;
		extern unsigned char shared;
		unsigned char shared;
		unsigned char shared = 0;
		static unsigned char x;
		static unsigned char helper(void) { x = 4; return x; }
		int result;
		unsigned char other(unsigned char);
		void main(void) {
			shared = 5;
			result = other(helper()) + x;
		}`, `
		extern unsigned char shared;
		static unsigned char x;
		static unsigned char helper(void) { x = 2; return x; }
		unsigned char other(unsigned char n) { return n + helper() + shared; }
	`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Globals) != 4 || len(p.Funcs) != 4 {
		t.Fatalf("unexpected symbols %+v", p)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 15 || m.mem["u0.x"] != 4 || m.mem["u1.x"] != 2 {
		t.Fatal(m.mem)
	}
}

func TestPixelOperations(t *testing.T) {
	p, err := ParseUnits(pair(`
		unsigned char pixel(unsigned char, unsigned char, unsigned char);
		unsigned char sample; unsigned char count; unsigned char direction;
		unsigned char response;
		void main(void) { response = pixel(sample, count, direction); }`, `
		static const unsigned char table[16] = {
		    0x00, 3, 12, 15, 48, 51, 60, 63, 192, 195, 204, 207, 240, 243, 252, 0xff,
		};
		static unsigned char splat(unsigned char x) { return table[x & 0x0f]; }
		unsigned char pixel(unsigned char v, unsigned char n, unsigned char right) {
		    if (right) return splat(v >> n);
		    return splat(v << n);
		}`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	for dir := 0; dir < 2; dir++ {
		for count := 0; count < 8; count++ {
			for b := 0; b < 256; b++ {
				m.mem["sample"], m.mem["count"], m.mem["direction"] = uint64(b), uint64(count), uint64(dir)
				m.budget = 100
				if _, err := m.run("main"); err != nil {
					t.Fatal(err)
				}
				x := b << count
				if dir != 0 {
					x = b >> count
				}
				var want uint64
				for k := 0; k < 4; k++ {
					if x&(1<<k) != 0 {
						want |= 3 << (2 * k)
					}
				}
				if got := m.mem["response"]; got != want {
					t.Fatalf("byte=%d count=%d dir=%d got=%d want=%d", b, count, dir, got, want)
				}
			}
		}
	}
}

func TestPromotionsAndScope(t *testing.T) {
	p := mustParseIR(t, `
		unsigned char n;
		unsigned char conv(unsigned char n) { return n; }
		int sign; unsigned int zero; int prec; int result;
		void main(void) {
			n = 5;
			sign = -2 >> 1u;
			zero = 65534U >> 1;
			prec = 0xff & 1 << 2 + 1;
			result = conv(257) + n;
		}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["sign"] != 65535 || m.mem["zero"] != 32767 || m.mem["prec"] != 8 || m.mem["result"] != 6 {
		t.Fatal(m.mem)
	}
}

func TestDeadBranches(t *testing.T) {
	p := mustParseIR(t, `
		static const unsigned char unused[2] = {1};
		unsigned char f(void) { return unused[0]; }
		void main(void){
			if (0) main();
			if (1) {} else f();
			while (0) main();
		}`)
	if len(p.Funcs) != 1 || len(p.Tables) != 0 {
		t.Fatal(p)
	}
	if _, err := newMachine(p).run("main"); err != nil {
		t.Fatal(err)
	}
}

func TestMultiUnitDiagnostics(t *testing.T) {
	for _, tc := range [][3]string{
		{"char x;void main(void){}", "char x;", "second.c:1:6: duplicate definition"},
		{"char x;void main(void){}", "extern int x;", "conflicting declaration"},
		{"volatile char x;void main(void){}", "extern char x;", "conflicting declaration"},
		{"void f(char);void main(void){}", "void f(void){}", "conflicting declaration"},
		{"void main(void){}", "void main(void){}", "duplicate definition"},
		{"void f(void);void main(void){f();}", "static void f(void){}", "first.c:1:1: unresolved call"},
		{"void f(void);void main(void){f();}", "void main(void); void f(void){main();}", "second.c:1:1: recursion: main -> f -> main"},
		{"extern char x;void main(void){x=1;}", "static char x;", "unresolved object x"},
		{"extern char a[];int x;void main(void){x=&a[0]!=0;}", "", "unresolved object a"},
		{"int f();int g(void){return f();}void main(void){g();}", "int f(int x){return x;}", "conflicting"},
		{"char x;void main(void){}", "void f(void){x=1;}", "undeclared object"},
		{"void main(char x){}", "", "main must"},
		{"void f(const char x){x=1;}void main(void){}", "", "assignment to const parameter"},
		{"void f(char x,char x){}void main(void){}", "", "duplicate parameter"},
		{"void f(char){}void main(void){}", "", "requires parameter names"},
		{"void f(char x){}void main(void){f();}", "", "expected 1 arguments"},
		{"void f(" + strings.Repeat("char,", 127) + "char);void main(void){}", "", "127 parameters"},
		{"static const char t[65025]={1};void main(void){}", "", "table size"},
		{"static const char t[1]={1,2};void main(void){}", "", "too many table entries"},
	} {
		if _, err := ParseUnits(pair(tc[0], tc[1])); err == nil || !strings.Contains(err.Error(), tc[2]) {
			t.Errorf("%q / %q: got %v, want %q", tc[0], tc[1], err, tc[2])
		}
	}
}

func TestDeclarationLists(t *testing.T) {
	p, err := ParseUnits(pair(`
		static char x=2, *ptr=&x, bytes[2]={3,4}, y=5;
		static const char a[1]={6}, b[2]={7,8};
		extern char x, other;
		int result, add(int,int);
		void main(void){
			unsigned long base=bytes[0], divisor=base+1;
			char c=*ptr, col_dat=c+bytes[1], f_col_dat=col_dat+y;
			result=add(f_col_dat,other)+a[0]+b[1]+divisor;
		}`, `
		char other=9;
		int add(int a, int b){return a+b;}
	`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 2+4+5+9+6+8+4 {
		t.Fatal(m.mem)
	}
}

func TestDeclarationListDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"char x,other;", "duplicate definition"},
		{"extern int x,other;", "conflicting declaration"},
		{"int x,f(){}", "function definition cannot share"},
		{"int x=1,x=2;", "duplicate definition"},
		{"int x,;", "identifier"},
	} {
		_, err := ParseUnits(pair("char other; void main(){}", tc[0]))
		if err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%q: got %v, want %q", tc[0], err, tc[1])
		}
	}
}

func TestAdjustedCompositeAcrossUnits(t *testing.T) {
	p, err := ParseUnits(pair(`
 typedef int Row[3];
 typedef int (*Op)(int);
 int apply(Row *, Op ops[],int);
 int inc(int v){return v+1;}
 volatile int result;
 void main(void){Row m[2]={{0},{1,2,8}};Op ops[1]={inc};result=apply(m,ops,1);}`,
		`int apply(int (*p)[3], int (**ops)(int),int i){return ops[0](p[i][2]);}`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 9 {
		t.Fatal(err, m.mem)
	}
}

func TestIdentifierListLinkage(t *testing.T) {
	const definition = `int get(c,p) int *p; unsigned char c; {return *p+c+sizeof c;}`
	for _, decl := range []string{"int get();", "int get(int,int *);"} {
		caller := decl + `int result;int x=40;void main(void){result=get(257,&x);}`
		for _, units := range [][]Unit{pair(caller, definition), pair(definition, caller)} {
			p, err := ParseUnits(units)
			if err != nil {
				t.Fatal(err)
			}
			m := newMachine(p)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if m.mem["result"] != 42 {
				t.Errorf("got %d, want 42", m.mem["result"])
			}
		}
	}
	if _, err := ParseUnits(pair("int get(unsigned char,int *);void main(void){}", definition)); err == nil {
		t.Fatal("accepted incompatible prototype")
	}
}
