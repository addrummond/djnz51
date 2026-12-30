package ir

import (
	"reflect"
	"strings"
	"testing"
)

func TestAutomaticScalars(t *testing.T) {
	p := mustParseIR(t, `
 unsigned char n;
 static unsigned char *const ptr=&n;
 unsigned int result;
 unsigned int accumulate(unsigned char arg) {
    unsigned int outer=arg;
    {
        unsigned long arg=65536UL;
        bool high=arg;
        const unsigned int one=high;
        outer+=one;
    }
    unsigned char n=arg, add=n+1;
    *ptr+=add;
    return outer+n;
 }
 void main(){
    n=1;
    result=accumulate(4);
    result+=accumulate(3);
    {unsigned char n=2; result+=n;}
    result+=n;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if want := map[string]uint64{"n": 10, "result": 28}; !reflect.DeepEqual(m.mem, want) {
		t.Fatalf("got %v want %v", m.mem, want)
	}
}

func TestIterationTargets(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      uint64
	}{
		{"update after continue", `for(unsigned char i=0,j=10;i<5;++i,--j){
    if(i==1)continue;
    if(i==4)break;
    result+=j;
 }`, 25},
		{"multiple actions", `int i,j;for(i=0,j=3;i<4;i++,j--){result+=i+j;}`, 12},
		{"do continue", `int i=0;do{++i;if(i==2)continue;result+=i;}while(i<3);`, 4},
		{"do once", `do {++result;}while(false);`, 1},
		{"nested", `unsigned char i=0;
 while(i<4){
    ++i;
    if(i==2)continue;
    for(;;){
        for(int j=0;j<=i;++j){if(j==3)break; ++result;}
        break;
    }
    if(i==3)break;
 }`, 5},
		{"omitted clauses", `for(;;){++result;if(result==3)break;}for(;false;)++result;`, 3},
		{"scope", `int i=5;for(int i=0;i<3;++i){int i=2; result+=i;}result+=i;`, 11},
		{"initializer each iteration", `for(int i=0;i<4;++i){int n=i+1;result+=n;++n;}`, 10},
		{"empty body", `for(result=0;result<10;result+=2);`, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParseIR(t, "unsigned int result; void main(){"+tc.src+"}")
			m := newMachine(p)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if got := m.mem["result"]; got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
}

func TestVolatileLocal(t *testing.T) {
	p := mustParseIR(t, `void main(){volatile unsigned char n=4;++n;}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	name := p.Funcs[0].Locals[0].Name
	if want := []access{{name, true, 4}, {name, false, 4}, {name, true, 5}}; !reflect.DeepEqual(want, m.trace) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}

func TestLocalDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"void main(){ int n; int n; }", "duplicate local"},
		{"void f(char n){char n;} void main(){}", "duplicate local"},
		{"void main(){const char n=2; ++n;}", "const local"},
		{"void main(){int const volatile n=1; n-=1;}", "const local"},
		{"void main(){{int n;} n=1;}", "undeclared object"},
		{"void main(){for(int n=0;n<2;++n){} n=0;}", "undeclared object"},
		{"void main(){void n;}", "void local"},
		{"void main(){extern char n=3;}", "block extern"},
		{"void main(){char x=1; static char n=x;}", "constant expression"},
		{"void main(){for(static int x=0;x<1;++x){}}", "static declaration"},
		{"void main(){{static int n;} n=1;}", "undeclared object"},
		{"void main(){static const char n=0; ++n;}", "const local"},
		{"void main(){char n; n();}", "not a declared function"},
		{"void f(){} void main(){int f;f();}", "not a declared function"},
		{"void main(){break;}", "break outside loop"},
		{"void main(){continue;}", "continue outside loop"},
		{"void main(){if(true)int x;}", "identifier"},
		{"void main(){for(;;)break;continue;}", "continue outside loop"},
	} {
		if _, err := Parse([]byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v want %q", tc.src, err, tc.want)
		}
	}
}

func TestVerifyAutomaticStorage(t *testing.T) {
	const src = `int g;void f(){int n=1;g=n;}void main(){f();int i=2;g=i;}`
	p := mustParseIR(t, src)
	p.Funcs[1].Locals[0].Name = p.Funcs[0].Locals[0].Name
	if err := p.Verify(); err == nil {
		t.Fatal("duplicate local accepted")
	}
	p = mustParseIR(t, src)
	for k, i := range p.Funcs[1].Code {
		if i.Op == OpLoad {
			p.Funcs[1].Code[k].Name = p.Funcs[0].Locals[0].Name
		}
	}
	if err := p.Verify(); err == nil {
		t.Fatal("cross-frame load accepted")
	}
}

func TestTrimLocals(t *testing.T) {
	p := mustParseIR(t, `void main(){int x; if(false){int y=4;} volatile int z=2;}`)
	if locals := p.Funcs[0].Locals; len(locals) != 1 || !locals[0].Volatile {
		t.Fatal(locals)
	}
}

func TestStaticLocals(t *testing.T) {
	p := mustParseIR(t, `
		typedef unsigned char uint8_t;
		struct Pair { int x, y; };
		int result;
		void tick(void) {
			static uint8_t v = 0, b[2] = {1, 2};
			static struct Pair pair = {3,4};
			static bool active=true;
			if(active) result+=pair.x;
			active=false;
			++v; result+=v;
			result+=b[1]++;
			pair.y+=1;
			result+=pair.y;
			{static uint8_t v=10; ++v; result+=v;}
			{static uint8_t v=20; ++v; result+=v;}
		}
		void main(){tick();tick();}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 3+1+2+5+11+21+2+3+6+12+22 {
		t.Fatal(m.mem)
	}
	if len(p.Bools) != 1 || len(p.Funcs[0].Locals) != 0 {
		t.Fatalf("unexpected storage: %+v", p)
	}
}

func TestStaticLocalTable(t *testing.T) {
	p := mustParseIR(t, `
		typedef unsigned char uint8_t;
		uint8_t result;
		void command(const uint8_t *seq, uint8_t len) {
			result=seq[len-1];
		}
		void display_minimum_noise(void) {
			static const uint8_t seq[]={0x8D,0x12,0x81,0x1};
			command(seq, sizeof(seq) / sizeof(seq[0]));
		}
		void main(){display_minimum_noise();}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if len(p.Tables) != 1 || len(p.Globals) != 1 || m.mem["result"] != 1 {
		t.Fatal(p.Tables, p.Globals, m.mem)
	}
}
