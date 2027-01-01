package ir

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func mustParseIR(t *testing.T, src string) *Program {
	t.Helper()
	p, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDebounce(t *testing.T) {
	src, err := cpp.Process("../../benchmarks/debounce.c", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(mustParseIR(t, string(src)))
	// The oracle spells out all expected volatile operations for each input.
	// R resets without reading the sample. Finish enters a silent infinite loop.
	var want []access
	for k, row := range [][2]string{
		{"000", "000"},
		{"H00000000000", "111111111100"},
		{"H000000000H0000000000", "111111111111111111110"},
		{"H0R0", "1100"},
		{"HH0000000000", "111111111110"},
	} {
		if k > 0 {
			want = append(want, access{"command", false, 2}, access{"response", true, 0})
		}
		for j, c := range row[0] {
			if c == 'R' {
				want = append(want, access{"command", false, 2})
			} else {
				var sample uint64
				if c == 'H' {
					sample = 128
				}
				want = append(want, access{"command", false, 1}, access{"sample", false, sample})
			}
			want = append(want, access{"response", true, uint64(row[1][j] - '0')})
		}
	}
	want = append(want, access{"command", false, 3})
	m.read = func(name string) (uint64, error) {
		k := len(m.trace)
		if k >= len(want) || want[k].write || want[k].name != name {
			return 0, fmt.Errorf("unexpected read of %s at %d", name, k)
		}
		return want[k].value, nil
	}
	if _, err := m.run("main"); err != timeout {
		t.Fatalf("expected to stop in finish loop, got %v", err)
	}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatalf("trace %v, want %v", m.trace, want)
	}
}

func TestExpressions(t *testing.T) {
	p := mustParseIR(t, `
		// promotion and truncation
		unsigned char b; int wide; int signed_result; int unsigned_result;
		int precedence; int nested; int call; int initial;
		static unsigned char f(void);
		static unsigned char f(void) {return 258;}
		void main(void) {
			initial = b;
			b = 255;
			wide = b + 1;
			b++;
			signed_result = -1 < 1;
			unsigned_result = -1 < 1U;
			precedence = 3 == 2 + 1 < 4;
			if (1) if (b) nested = 2; else nested = 3;
			call = 300 - f() - 1;
		}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint64{"initial": 0, "b": 0, "wide": 256, "signed_result": 1, "unsigned_result": 0, "precedence": 0, "nested": 3, "call": 297} {
		if got, ok := m.mem[name]; !ok || got != want {
			t.Errorf("%s=%d want %d", name, got, want)
		}
	}
}

func TestLoop(t *testing.T) {
	m := newMachine(mustParseIR(t, "volatile char b; void main(void){b=254; while(b) ++b;}"))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"b", true, 254}, {"b", false, 254}, {"b", false, 254}, {"b", true, 255}, {"b", false, 255}, {"b", false, 255}, {"b", true, 0}, {"b", false, 0}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatal(m.trace)
	}
}

func TestDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"/*", "unterminated"},
		{"\n #define X 1", "2:2:"},
		{"void main(void) {", `expected "}"`},
		{"void main(void){x = 1;}", "undeclared"},
		{"void main(void){ main = 0; }", "is a function"},
		{"void main(void){ main(1); }", "expected"},
		{"void main(void){ main(); }", "main -> main"},
		{"void f(void);void main(void){f();}void f(void){main();}", "main -> f -> main"},
		{"void f(void);void main(void){f();}", "unresolved"},
		{"void main(void){int local,local;}", "duplicate local"},
		{"int b;char b;void main(void){}", "duplicate"},
		{"int b;void main(void){b();}", "not a declared function"},
		{"void f(void){}int b;void main(void){b=f();}", "void expression"},
		{"void main(void){return 2;}", "value returned"},
		{"int f(void){return;}void main(void){f();}", "expected a return value"},
		{"int b;void main(void){b=9223372036854775808;}", "unsupported integer literal"},
		{"int b;void main(void){b=018;}", "unsupported integer literal"},
		{"void main(void){" + strings.Repeat("{", 600), "nesting too deep"},
	} {
		if _, err := Parse([]byte(tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("Parse(%q): %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestReachability(t *testing.T) {
	p := mustParseIR(t, `void unused(void){unused();} void main(void){return; unused();}`)
	if len(p.Funcs) != 1 || len(p.Funcs[0].Code) != 1 {
		t.Fatal(p)
	}
}

func TestVerify(t *testing.T) {
	for _, invalid := range []Inst{
		{Op: OpJmp, Target: 20},
		{Op: OpRet, X: 0},
		{Op: OpLoad, Name: "bad", Dst: 0},
		{Op: OpConst, Dst: -1},
		{Op: OpSub, X: 0, Y: 0, Dst: 0},
		{Op: OpJz, X: 0, Target: 0},
		{Op: OpInvalid},
	} {
		f := Func{Name: "main", Temps: []Type{Int}, Code: []Inst{invalid, {Op: OpRet, X: -1}}}
		p := Program{Funcs: []Func{f}}
		if p.Verify() == nil {
			t.Errorf("accepted bad instruction %+v", invalid)
		}
	}
	p := mustParseIR(t, "void main(void){}")
	p.Funcs[0].Code = []Inst{{Op: OpConst}}
	if p.Verify() == nil {
		t.Fatal("missing terminator")
	}
}

func FuzzParse(f *testing.F) {
	f.Add("void main(void){while(1){}}")
	f.Add("volatile char a; void main(void){if(a){--a;}}")
	f.Add("void main(){for(int i=0;i<4;++i){if(!i)continue;break;}}")
	f.Add("void main(){do{int k=0;}while(false);}")
	f.Add("/*")
	f.Fuzz(func(t *testing.T, s string) { _, _ = Parse([]byte(s)) })
}

func TestPackedCharacterWidth(t *testing.T) {
	mustParseIR(t, `static_assert('\u00e9' == '\xc3\xa9');
	static_assert((unsigned)'\xff\xff' == 65535u);
	int result;
	void main(void){result='\u00e9';}`)
}
