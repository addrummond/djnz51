package ir

import (
	"strings"
	"testing"
)

func TestInterruptLinkage(t *testing.T) {
	units := pair(`
 volatile unsigned char value;
 unsigned char mode;
 unsigned char result;
 void main(){result=value+mode;}
 `, `
 extern volatile unsigned char value;
 extern unsigned char mode;
 static const unsigned char levels[2]={1,4};
 static void sample(){value=levels[mode];}
 void tick(){sample();}
 void pulse(){value=0;}
 void unused(){}
 `)
	bindings := map[int]string{4: "pulse", 0: "tick"}
	p, err := ParseUnitsWithInterrupts(units, bindings)
	if err != nil {
		t.Fatal(err)
	}
	delete(bindings, 0)
	if p.Interrupts[0] != "tick" || len(p.Funcs) != 4 || len(p.Tables) != 1 {
		t.Fatalf("handler linkage: %+v", p)
	}
	m := newMachine(p)
	for _, name := range []string{"tick", "main", "pulse"} {
		if _, err := m.run(name); err != nil {
			t.Fatal(err)
		}
	}
	if m.mem["result"] != 1 || m.mem["value"] != 0 {
		t.Fatal(m.mem)
	}
	// Optimizer rewrites must preserve the same invariants as source input.
	p.Globals[0].Volatile = false
	if err := p.Verify(); err == nil || !strings.Contains(err.Error(), "must be volatile") {
		t.Fatalf("shared mutation escaped verification: %v", err)
	}
	p.Globals[0].Volatile = true
	p.Interrupts[0] = "u1.sample"
	if err := p.Verify(); err == nil || !strings.Contains(err.Error(), "external") {
		t.Fatalf("internal handler escaped verification: %v", err)
	}
}

func TestInterruptDiagnostics(t *testing.T) {
	tick := map[int]string{1: "tick"}
	const basic = "void main(){} void tick(){}"
	for _, tc := range []struct {
		name, src string
		vectors   map[int]string
		want      string
	}{
		{"bounds", basic, map[int]string{5: "tick", -1: "main"}, "vector -1"},
		{"high", basic, map[int]string{5: "tick"}, "vector 5"},
		{"duplicate", basic, map[int]string{2: "tick", 1: "tick"}, "vectors 1 and 2"},
		{"main", basic, map[int]string{0: "main"}, "main cannot"},
		{"missing", "void main(){} void tick();", tick, "external void tick(void)"},
		{"static", "void main(){} static void tick(){}", tick, "external"},
		{"type", "void main(){} int tick(){return 1;}", tick, "external void tick(void)"},
		{"args", "void main(){} void tick(char p){}", tick, "external void tick(void)"},
		{"call", "void tick(){} void main(){tick();}", tick, "cannot call interrupt handler tick"},
		{"callMain", "void main(){} void tick(){main();}", tick, "main shared by main and tick"},
		{"missingCallee", "void helper(); void main(){} void tick(){helper();}", tick, "unresolved call to helper"},
		{"alias", "char g; static char *p=&g; char x; void main(){x=g;} void tick(){*p=1;}", tick, "object g shared by main and tick must be volatile"},
		{"indexed", "char buf[2]; char x; void main(){x=buf[0];} void tick(){buf[1]=2;}", tick, "object buf shared"},
		{"field", "struct T{char n;}; struct T g; void main(){g.n=0;} void tick(){++g.n;}", tick, "object g.n shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseUnitsWithInterrupts([]Unit{{"irq.c", []byte(tc.src)}}, tc.vectors)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDeviceInterruptSharing(t *testing.T) {
	p := mustParseIR(t, "char count; char local; [[djnz51::interrupt(7)]] void tick() { ++count; } void main(){local=count;}")
	if !p.Globals[0].Volatile || p.Globals[1].Volatile {
		t.Fatal(p.Globals)
	}
}

func TestInterruptSpecialization(t *testing.T) {
	src := `
 volatile unsigned char total;
 static void bump(unsigned char *p){ ++*p; }
 void helper(unsigned char n){ static volatile unsigned char calls; unsigned char x=n; bump(&x); total+=x+(++calls); }
 void main(void){helper(1);}
 void tick(void){helper(2);}
 void pulse(void){helper(3);}`
	p, err := ParseUnitsWithInterrupts([]Unit{{"irq.c", []byte(src)}}, map[int]string{1: "tick", 3: "pulse"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Funcs) != 9 {
		t.Fatalf("expected three independent call trees, got %d functions", len(p.Funcs))
	}
	m := newMachine(p)
	for _, name := range []string{"main", "tick", "pulse"} {
		if _, err := m.run(name); err != nil {
			t.Fatal(err)
		}
	}
	if m.mem["total"] != 15 {
		t.Fatal(m.mem)
	}
}

func TestInterruptCycle(t *testing.T) {
	const src = "void other(void); void helper(){other();} void other(){helper();} void main(){} void tick(){helper();}"
	p, err := ParseUnitsWithInterrupts([]Unit{{"irq.c", []byte(src)}}, map[int]string{1: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Funcs {
		if f.Name == "helper" && f.Recursion != nil {
			t.Fatal("tail cycle allocated a frame")
		}
	}
}
