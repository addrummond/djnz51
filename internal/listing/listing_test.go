package listing

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		pc     int
		b      []byte
		text   string
		target int
	}{
		{0, []byte{0x85, 0x11, 0x20}, "MOV 0x20, 0x11", -1},
		{0, []byte{0x75, 0x11, 0x20}, "MOV 0x11, #0x20", -1},
		{0, []byte{0x4a}, "ORL A, R2", -1},
		{0, []byte{0x8e, 12}, "MOV 0x0C, R6", -1},
		{0, []byte{0x7d, 1}, "MOV R5, #0x01", -1},
		{0, []byte{0x90, 0x80, 0x10}, "MOV DPTR, #0x8010", -1},
		{0x7fe, []byte{0x71, 0x55}, "ACALL", 0xb55},
		{0x120, []byte{0x20, 0xaf, 0xfa}, "JB 0xAF,", 0x11d},
		{0x120, []byte{0xb4, 0x12, 0x03}, "CJNE A, #0x12,", 0x126},
	} {
		op, n, dst := decode(tc.pc, tc.b, false)
		if op != tc.text || n != len(tc.b) || dst != tc.target {
			t.Errorf("% X: %s %d %x", tc.b, op, n, dst)
		}
	}
}

func TestRelaxedBranch(t *testing.T) {
	var a mcs51.Asm
	a.Line(1)
	a.Jump("JZ", "target")
	a.Line(0)
	for range 160 {
		a.Emit("DB", 0x02)
	}
	a.Label("target")
	a.Emit("RET")
	img, labels, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	src := &mcs51.SourceListing{Rows: []mcs51.Origin{{File: "test.c", Line: 1}}, Sources: new(cpp.Sources)}
	r, err := build("test", mcs51.Output{Image: img, Listing: lst}, src)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].Op != "JNZ" || r.Rows[0].Target != r.Rows[2].PC || r.Rows[1].Target != labels["target"] || r.Rows[1].Line != 1 || r.Rows[2].Op != "DB 0x02" || r.Rows[2].File != -1 {
		t.Fatal(r.Rows[:3])
	}
}

func TestSourceSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	header := filepath.Join(dir, "helper.h")
	put := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(path, "volatile unsigned char v;\n#include \"helper.h\"\nvoid main(void){\n set();\n v++;\n}\n")
	const fragment = "</script><script>alert(7)</script>"
	for _, pad := range []string{"", "\n", "\n\n"} {
		put(header, pad+"#line 300 \"virtual.c\"\nstatic void set(void){\n v=7; // "+fragment+"\n}\n")
		src := new(mcs51.SourceListing)
		out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
		if err != nil {
			t.Fatal(err)
		}
		put(header, "#error changed after preprocessing")
		r, err := build("example", out, src)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, ins := range r.Rows {
			if ins.Origin == "set" && ins.Line == 3+len(pad) {
				if ins.File < 0 || r.Paths[ins.File] != header || !strings.Contains(r.Files[ins.File][ins.Line-1], fragment) {
					t.Fatal(ins)
				}
				found = true
			}
		}
		if !found {
			t.Fatal(r.Rows)
		}
		var buf bytes.Buffer
		if err := render(&buf, fragment, out, src); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), fragment) || !strings.Contains(buf.String(), "alert(7)") || strings.Count(buf.String(), "</script>") != 1 {
			t.Fatal("unsafe or missing source text")
		}
	}
}

func TestFileSwitchInFunction(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "main.c")
	inc := filepath.Join(dir, "init.inc")
	for path, text := range map[string]string{
		main: "volatile unsigned char v;\nvoid main(void){\n#include \"init.inc\"\n#line 900 \"generated.c\"\n v=99;\n}\n",
		inc:  "v=6;\nv=7;\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{main}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("test", out, src)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, ins := range r.Rows {
		if ins.File >= 0 {
			found[r.Files[ins.File][ins.Line-1]] = true
		}
	}
	if !found["v=6;"] || !found[" v=99;"] || found["v=7;"] {
		t.Fatal(found)
	}
}

func TestDefinitionAndReturnLocations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.c")
	for _, pad := range []string{"", "\n\n"} {
		src := "volatile unsigned char x;\n" + pad + "void main(void) {\n x++;\n}\n"
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		listing := new(mcs51.SourceListing)
		out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: listing})
		if err != nil {
			t.Fatal(err)
		}
		r, err := build("test", out, listing)
		if err != nil {
			t.Fatal(err)
		}
		f := r.Functions[0]
		if f.Name != "main" || f.Line != 2+len(pad) || r.Paths[f.File] != path {
			t.Fatal(f)
		}
		var found bool
		for _, ins := range r.Rows {
			if ins.PC == f.PC && (ins.Op == "RET" || ins.Line != f.Line+1) {
				t.Fatal(ins)
			}
			if ins.Owner == f.Name && ins.Op == "RET" {
				found = true
				if ins.Line != f.Line+2 {
					t.Fatal(ins)
				}
			}
		}
		if !found {
			t.Fatal("missing implicit return")
		}
	}
}

func TestSourceHintIsNotAnOperand(t *testing.T) {
	ref := mcs51.Origin{File: "sample.c", Function: "sample", Line: 22}
	src := &mcs51.SourceListing{
		Sources:   new(cpp.Sources),
		Rows:      []mcs51.Origin{ref, ref, ref},
		RowHints:  []string{"Read reading", "", "Read reading"},
		Variables: map[mcs51.Origin][]mcs51.Variable{ref: {{Name: "reading", Symbol: "reading", Width: 2}}},
	}
	out := mcs51.Output{
		Image:   map[uint32]byte{0: 0xc3, 1: 0xe5, 2: 0x7a, 3: 0xc2, 4: 0x20},
		Listing: "0000  C3  L22  CLR\n0001  E5 7A  L22  MOVAD\n0003  C2 20  L22  CLR\n",
		Map: mcs51.Map{Locations: map[string]place.Location{
			"reading": {Space: place.DATA, Address: 0x7a},
			"flag":    {Space: place.BIT, Address: 0x20},
		}},
	}
	r, err := build("sample", out, src)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].Note != "" || r.Rows[0].SourceHint != "Read reading" ||
		r.Rows[1].Note != "0x7A reading[0]" || r.Rows[2].Note != "0x20 flag" || r.Rows[2].SourceHint != "" {
		t.Fatalf("unexpected annotations: %+v", r.Rows)
	}
}

func TestOperandNames(t *testing.T) {
	ref := mcs51.Origin{File: "f.c", Line: 7}
	s := symbols{global: map[operand]string{{32, false}: "x", {32, true}: "flag", {33, false}: "y"}, scoped: map[mcs51.Origin]map[operand]string{ref: {{32, false}: "v[1]"}}}
	for _, tc := range []struct {
		b    []byte
		want string
	}{
		{[]byte{0x85, 32, 33}, "0x21 y, 0x20 v[1]"},
		{[]byte{0x75, 32, 33}, "0x20 v[1]"},
		{[]byte{0x20, 32, 33}, "0x20 flag"},
		{[]byte{0x74, 32}, ""},
		{[]byte{0x80, 32}, ""},
	} {
		if got := s.note(tc.b, ref); got != tc.want {
			t.Errorf("%x: %s", tc.b, got)
		}
	}
	addName(s.scoped[ref], operand{32, false}, "other")
	if s.note([]byte{0xe5, 32}, ref) != "" {
		t.Fatal("ambiguous address")
	}
}

func TestInstructionReference(t *testing.T) {
	for op := range 256 {
		text, n, _ := decode(0, []byte{byte(op), 0, 0}, false)
		if n == 0 {
			continue
		}
		mnemonic, _, _ := strings.Cut(text, " ")
		doc := reference[mnemonic]
		if doc.Summary == "" || doc.Detail == "" {
			t.Errorf("missing help for %02X %s", op, text)
		}
	}
}

func TestFusedDivisionSources(t *testing.T) {
	for _, tc := range []struct{ name, stmt string }{
		{"scalar", "digit = v % 10UL;"},
		{"indexed", "buf[i+1] = 1 + (unsigned char)(v % 10) * 5;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "digits.c")
			for _, sep := range []string{"\n", "\n\n", " "} {
				code := "unsigned long v; unsigned char digit, i, buf[12];\nvoid main(void) {\n" + tc.stmt + sep + "v /= 10UL;\n}\n"
				if err := os.WriteFile(path, []byte(code), 0600); err != nil {
					t.Fatal(err)
				}
				src := new(mcs51.SourceListing)
				out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
				if err != nil {
					t.Fatal(err)
				}
				r, err := build("digits", out, src)
				if err != nil {
					t.Fatal(err)
				}
				quotient := 3 + strings.Count(sep, "\n")
				loop, store := false, false
				for _, ins := range r.Rows {
					if ins.Owner != "main" || ins.Line != 3 {
						continue
					}
					if loop {
						store = true
					}
					if !loop && quotient != 3 {
						if len(ins.Others) != 1 || ins.Others[0].Line != quotient || ins.Others[0].File != ins.File {
							t.Fatalf("wrong origins for %v\n%s", ins, out.Listing)
						}
					} else if len(ins.Others) != 0 {
						t.Fatalf("extra origin for %v", ins)
					}
					if strings.HasPrefix(ins.Op, "DJNZ ") {
						loop = true
					}
				}
				if !loop || !store {
					t.Fatalf("expected division loop and separate digit store\n%s", out.Listing)
				}
			}
		})
	}
}

func TestCaseFirstSwitchNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "switch.c")
	const program = `volatile unsigned char state, result;
void main(void) {
 switch(state) {
 case 0: result=1; break;
 case 1: result=2; break;
 case 2: result=3; break;
 case 3: result=4; break;
 case 4: result=5; break;
 }
 switch(state) {case 0: result=6; break; case 1: result=7; break;}
}`
	if err := os.WriteFile(path, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("switch", out, src)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, row := range r.Rows {
		if row.Note == mcs51.CaseFirstNote {
			count++
			if row.Line != 3 || !strings.HasSuffix(row.Op, "JMP") || row.Target <= row.PC {
				t.Fatal(row)
			}
		}
	}
	if count != 1 || strings.Count(out.Listing, mcs51.CaseFirstNote) != 1 {
		t.Fatal(out.Listing)
	}
}

func TestUnusedDefinitions(t *testing.T) {
	dir := t.TempDir()
	put := func(file, text string) string {
		path := filepath.Join(dir, file)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put("common.h", "static int used(int x){return x+1;}\n")
	main := put("main.c", "#include \"common.h\"\nvolatile int v;\nvoid main(void){v=used(v);}\n")
	for _, pad := range []string{"", "\n\n"} {
		other := put("other.c", "#include \"common.h\"\n"+pad+"static int unused(void){\n return used(2);\n}\n")
		src := new(mcs51.SourceListing)
		out, err := mcs51.CompileFilesWithOptions([]string{main, other}, nil, nil, mcs51.Options{Listing: src})
		if err != nil {
			t.Fatal(err)
		}
		r, err := build("test", out, src)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Unused) != 1 || r.Paths[r.Unused[0].File] != other || r.Unused[0].Line != 2+len(pad) || r.Unused[0].End != 4+len(pad) {
			t.Fatalf("unexpected unused definitions: %+v", r.Unused)
		}
	}
}

func TestRecursionListing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sum.c")
	const program = `volatile unsigned int n,result;
unsigned int sum(unsigned int x) {
 if (!x) return 0;
 return x + sum(x-1);
}
void main(void){for(;;)result=sum(n);}`
	if err := os.WriteFile(path, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("sum", out, src)
	if err != nil {
		t.Fatal(err)
	}
	header, trap := false, false
	for _, fn := range r.Functions {
		if fn.Name == "sum" && fn.Recursion != nil {
			header = fn.Recursion.Automatic && fn.Recursion.Depth > 2 && *fn.Recursion == out.Map.Recursion["sum"]
		}
	}
	for _, row := range r.Rows {
		if row.Note == "Trap: Recursion depth exceeded" && row.Line == 4 && row.Target == row.PC {
			trap = true
		}
	}
	if !header || !trap {
		t.Fatalf("header %v trap %v", header, trap)
	}
}

func TestAssertListing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "check.c")
	const program = `#include <assert.h>
#define LIMIT 7
volatile unsigned char n;
void main(void) {
 assert(n < LIMIT);
 assert(n != 2);
 for (;;) {}
}`
	for _, shift := range []int{0, 1, 1} {
		if err := os.WriteFile(path, []byte(strings.Repeat("\n", shift)+program), 0600); err != nil {
			t.Fatal(err)
		}
		src := new(mcs51.SourceListing)
		out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
		if err != nil {
			t.Fatal(err)
		}
		r, err := build("assert", out, src)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]int{"Trap: assert(n < LIMIT)": 5 + shift, "Trap: assert(n != 2)": 6 + shift}
		for _, row := range r.Rows {
			if !strings.HasPrefix(row.Note, "Trap:") {
				continue
			}
			if row.Line != want[row.Note] || row.File < 0 || r.Paths[row.File] != path || row.PC != row.Target {
				t.Fatalf("bad assertion site: %+v", row)
			}
			delete(want, row.Note)
		}
		if len(want) > 0 {
			t.Fatal(want, out.Listing)
		}
	}
}

func TestHandwrittenInstructions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rotate.c")
	if err := os.WriteFile(path, []byte(`void main(){
 __asm__ volatile("MOV R1,#4\nloop: RR A\nDJNZ R1,loop");
}`), 0600); err != nil {
		t.Fatal(err)
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	report, err := build("rotate", out, src)
	if err != nil {
		t.Fatal(err)
	}
	var rows []instruction
	for _, r := range report.Rows {
		if r.Handwritten {
			if r.File < 0 || r.Line != 2 {
				t.Fatal(r)
			}
			rows = append(rows, r)
		}
	}
	if len(rows) != 3 || rows[0].Op != "MOV R1, #0x04" || rows[1].Op != "RR A" || rows[2].Target != rows[1].PC {
		t.Fatal(rows)
	}
}

func TestDeviceNotes(t *testing.T) {
	dev, _ := target.Parse("efm8sb1")
	s := newSymbols(mcs51.Map{Target: dev}, &mcs51.SourceListing{})
	for _, tc := range []struct {
		b    []byte
		want string
	}{
		{[]byte{0x75, 0xa9, 0x10}, "CLKDIV=SYSCLK_DIV_2"},
		{[]byte{0xd2, 0x92}, "P1_2"},
		{[]byte{0xe5, 0x99}, "SBUF0 (page 00)"},
		{[]byte{0xe5, 0x99}, "P0DRV (page 0F)"},
	} {
		if got := s.note(tc.b, mcs51.Origin{}); !strings.Contains(got, tc.want) {
			t.Fatal(got)
		}
	}
}

func TestConstantCloneDefinition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "average.c")
	code := `long a[8]; volatile long input,out;
long average(const long *p,unsigned char n){
 long sum=0;
 for(unsigned char i=0;i<n;i++) sum+=p[i];
 return sum/n;
}
void main(void){
 for(;;){
  for(unsigned char i=0;i<8;i++) a[i]=input;
  out=average(a,8);
  out=average(a,4);
 }
}`
	if err := os.WriteFile(path, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("average", out, src)
	if err != nil {
		t.Fatal(err)
	}
	const clone = "average.const1"
	found := false
	for _, fn := range r.Functions {
		if fn.Name == clone {
			found = true
			if fn.File < 0 || fn.Line != 2 {
				t.Fatal(fn)
			}
		}
	}
	if !found {
		t.Fatal("missing specialized average")
	}
	for _, row := range r.Rows {
		if row.Owner == clone && row.Origin == "average" {
			t.Fatal("clone shown as inlined", row)
		}
	}
}

func TestCarryMaskListings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mask.c")
	const program = `[[djnz51::sfr(0x90)]] volatile unsigned char P;
[[djnz51::sbit(P, 2)]] volatile bool b;
volatile unsigned char x;
void main(void){while(1){x=b?16:0; x=b?0:8; x=b?255:0;}}`
	if err := os.WriteFile(path, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("mask", out, src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"0 or 0x10", "0 or 0x08", "0xFF"} {
		found := false
		for _, row := range r.Rows {
			found = found || strings.Contains(row.Idiom, want)
		}
		if !found || !strings.Contains(out.Listing, want) {
			t.Errorf("missing %q\n%s", want, out.Listing)
		}
	}
}

func TestBuiltinSourceSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "print.c")
	const code = `#include <stdio.h>
volatile float a,b;
void main(void) {
 a = a / b;
 printf("%d\n", (int)a);
 for (;;) {}
}`
	if err := os.WriteFile(path, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8sb1")
	for range 2 {
		src := new(mcs51.SourceListing)
		out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Target: dev, Semihosting: 32, Listing: src})
		if err != nil {
			t.Fatal(err)
		}
		r, err := build("print", out, src)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"<djnz51/djnz51/format.h>": "printf(", "<semihosting>": "__c2_trap(", "<softfloat>": "__fp32_"}
		for _, fn := range r.Functions {
			if fn.File < 0 {
				continue
			}
			name := r.Paths[fn.File]
			text, ok := want[name]
			if ok && fn.Line > 0 && fn.Line <= len(r.Files[fn.File]) && strings.Contains(r.Files[fn.File][fn.Line-1], text) {
				delete(want, name)
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing function source for %v in %v", want, r.Paths)
		}
	}
}

func TestSpecializedLiteral(t *testing.T) {
	// The same cached convention can describe a different literal on rebuild.
	abi := mcs51.Convention{Specialized: true, Arguments: []string{"p → literal.0 + R5"}, Pointers: []mcs51.PointerArgument{{Name: "p", Base: "literal.0", OffsetLocation: "R5"}}}
	src := &mcs51.SourceListing{Literals: map[string][]byte{"literal.0": []byte("a\n\x00")}}
	f := function{Convention: abi}
	f.describeLiterals(src, "read")
	if f.Arguments[0] != `p → "a\n" + R5` {
		t.Fatal(f.Arguments)
	}
	src.Literals["literal.0"] = []byte("b\"\x00")
	src.Offsets = map[string]map[int]uint64{"read": {0: 1}}
	f = function{Convention: abi}
	f.describeLiterals(src, "read")
	if f.Arguments[0] != `p = "b\"" + 1 (offset in R5)` || abi.Arguments[0] != "p → literal.0 + R5" {
		t.Fatal(f.Arguments, abi.Arguments)
	}
}

func TestSpecializedPrimes(t *testing.T) {
	dev, _ := target.Parse("efm8sb1")
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{"../../benchmarks/primes.c"}, nil, nil, mcs51.Options{Target: dev, Listing: src, Semihosting: 32})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("primes", out, src)
	if err != nil {
		t.Fatal(err)
	}
	found, removed := false, false
	for _, f := range r.Functions {
		if strings.HasSuffix(f.Name, ".__decimal_printf") && f.Specialized && f.End > f.Line && f.Arguments[0] == `fmt = "%d\n"` {
			found = true
		}
	}
	for _, note := range r.Remarks {
		if note.Kind != "Branch removed" {
			continue
		}
		if strings.Contains(r.Files[note.File][note.Line-1], "magnitude = va_arg(args, unsigned)") {
			removed = true
		}
		for _, row := range r.Rows {
			if row.File == note.File && row.Line == note.Line {
				t.Fatalf("dimmed live line %d", row.Line)
			}
		}
	}
	if !found || !removed {
		t.Fatalf("specialized %v, removed unsigned conversion %v", found, removed)
	}
}

func TestMetadataSource(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	var src mcs51.SourceListing
	out, err := mcs51.CompileFilesWithOptions([]string{"../../benchmarks/board/main.c"}, nil, nil, mcs51.Options{Target: dev, Listing: &src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("board", out, &src)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Metadata {
		if f.Schema == "sb1.pin.v1" && f.Group == "0" && f.Item == "2" && f.Field == "role" {
			for _, l := range f.Links {
				if strings.Contains(r.Files[l.File][l.Line-1], "[2] = SMB0_SDA") {
					return
				}
			}
		}
	}
	t.Fatal("missing SDA initializer link")
}
