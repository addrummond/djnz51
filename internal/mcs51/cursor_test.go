package mcs51

import (
	"strings"
	"testing"
)

func TestIDATACursors(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 [[djnz51::idata]] volatile unsigned char x[16],y[16];
 void main(void){for(;;){
   if(command==3){for(;;){}}
   unsigned char p=sample&7;
   ++p; x[p]=sample;
   ++p; x[p]=command;
   if(sample&8){++p; x[p]=sample;}
   ++p; x[p]=command;
   for(unsigned char i=0;i<16;++i)y[i]=x[i]^sample;
   response=y[p]+y[p-1]+y[(sample&7)+1]+p;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for x := range 256 {
		p, prev := (x&7)+3, 1
		if x&8 != 0 {
			p++
			prev = x
		}
		inputs = append(inputs, byte(x))
		want = append(want, byte((x^1)+(prev^x)+p))
	}
	runStorage(t, src, out, inputs, want)
	if !strings.Contains(out.Listing, "MOV@R1D") || !strings.Contains(out.Listing, "INCR [0]") {
		t.Error(out.Listing)
	}
}

func TestCursorGuards(t *testing.T) {
	for _, kind := range []string{"advance", "alias", "merge", "skipped", "clobber", "call", "carry", "acc", "different", "double"} {
		t.Run(kind, func(t *testing.T) {
			var a Asm
			addr := func(r, base int) { a.Emit("MOVAR", r); a.Emit("ADDI", base); a.Emit("MOVRA", 0); a.Emit("MOV@R0D", 33) }
			addr(5, 128)
			if kind == "skipped" {
				a.Jump("JZ", "join")
			}
			a.Emit("INCR", 5)
			r, base := 5, 128
			switch kind {
			case "alias":
				a.Emit("MOVRD", 3, 5)
				r = 3
			case "merge":
				a.Jump("JZ", "join")
				a.Emit("MOVRI", 2, 1)
			case "clobber":
				a.Emit("MOVRI", 0, 88)
			case "call":
				a.Jump("LCALL", "other")
			case "different":
				base = 140
			case "double":
				a.Emit("INCR", 5)
			}
			a.Label("join")
			addr(r, base)
			if kind == "carry" {
				a.Emit("RLC")
			}
			if kind == "acc" {
				a.Emit("MOVDA", 34)
			}
			a.Emit("RET")
			a.refs = bindRegisterLabels(a.nodes)
			defer a.refs.release()
			reuseIDATA(&a, map[string]byte{"main": 0})
			count := 0
			for _, n := range a.nodes {
				if n.op == opINCR && n.args[0] == 0 {
					count++
				}
			}
			if (count == 1) != (kind == "advance" || kind == "alias" || kind == "merge") {
				t.Fatalf("%d advances", count)
			}
		})
	}
}

func TestCursorLoopGuards(t *testing.T) {
	for _, kind := range []string{"loop", "live index", "live pointer", "scratch", "entry", "extra use", "counter"} {
		t.Run(kind, func(t *testing.T) {
			var a Asm
			a.Label("main")
			if kind == "entry" {
				a.Jump("JZ", "loop")
			}
			a.Emit("MOVRI", 4, 128)
			a.Emit("MOVRI", 5, 16)
			a.Label("loop")
			a.Emit("MOVRD", 0, 4)
			a.Emit("MOV@R0D", 25)
			if kind == "scratch" {
				a.Emit("MOVRA", 0)
			}
			if kind == "extra use" {
				a.Emit("MOVAR", 4)
			}
			a.Emit("INCR", 4)
			r := 5
			if kind == "counter" {
				r = 4
			}
			a.Jump("DJNZ", "loop", r)
			if kind == "live index" {
				a.Emit("MOVDR", 11, 4)
			}
			if kind == "live pointer" {
				a.Emit("MOVDR", 11, 0)
			}
			a.Emit("MOVRI", 4, 0)
			a.Emit("RET")
			a.refs = bindRegisterLabels(a.nodes)
			defer a.refs.release()
			reuseIDATA(&a, map[string]byte{"main": 0})
			for _, n := range a.nodes {
				if n.op == opMOVRI && n.args[1] == 128 && (n.args[0] == 0) != (kind == "loop") {
					t.Fatalf("cursor assigned R%d", n.args[0])
				}
			}
		})
	}
}

func TestCursorCopyAcrossBranch(t *testing.T) {
	for _, used := range []bool{false, true} {
		var a Asm
		a.Label("main")
		addr := func(r int) { a.Emit("MOVAR", r); a.Emit("ADDI", 128); a.Emit("MOVRA", 0); a.Emit("MOV@R0D", 33) }
		addr(5)
		a.Emit("INCR", 5)
		a.Emit("MOVDR", 6, 5)
		a.Jump("JZ", "join")
		if used {
			a.Emit("MOVDR", 34, 6)
		}
		a.Label("join")
		addr(6)
		a.Emit("RET")
		a.refs = bindRegisterLabels(a.nodes)
		reuseIDATA(&a, map[string]byte{"main": 0})
		a.refs.release()
		kept := false
		for _, n := range a.nodes {
			if n.op == opMOVDR && n.args[0] == 6 {
				kept = true
			}
		}
		if kept != used {
			t.Fatal(used, a.nodes)
		}
	}
}

func TestCursorFunctionBoundaries(t *testing.T) {
	var a Asm
	results := map[string]byte{"first": 0, "shared": 0, "last": 0}
	for _, name := range []string{"first", "shared", "last"} {
		a.Label(name)
		addr := func() { a.Emit("MOVAR", 5); a.Emit("ADDI", 128); a.Emit("MOVRA", 0); a.Emit("MOV@R0D", 33) }
		addr()
		a.Emit("INCR", 5)
		addr()
		if name == "shared" {
			a.Jump("JMP", "exit")
		} else {
			if name == "last" {
				a.Label("exit")
				a.Emit("MOVDI", 34, 0)
			}
			a.Emit("RET")
		}
	}
	a.refs = bindRegisterLabels(a.nodes)
	defer a.refs.release()
	reuseIDATA(&a, results)
	name := ""
	for _, n := range a.nodes {
		if _, ok := results[n.label]; ok && n.kind == labelNode {
			name = n.label
		}
		if n.op == opINCR && n.args[0] == 0 {
			results[name]++
		}
	}
	if results["first"] != 1 || results["last"] != 1 || results["shared"] != 0 {
		t.Fatal(results)
	}
}
