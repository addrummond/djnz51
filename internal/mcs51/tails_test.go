package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestSharedTails(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned char left(unsigned char n){return (n+3)^99;}
 unsigned char right(unsigned char n){return (n+7)^99;}
 unsigned char dispatch(unsigned char n){
 if(n&1)return left(n);
 return right(n);
 }
 void main(){
 while(1){
 if(command==3){while(1){}}
 response=dispatch(sample);
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "JMP @tail.") || !strings.Contains(out.Listing, "JMP left") || !strings.Contains(out.Listing, "JMP right") {
		t.Fatal(out.Listing)
	}
	var in, want []byte
	for i := range 256 {
		n := byte(i)
		in = append(in, n)
		if n&1 != 0 {
			n += 3
		} else {
			n += 7
		}
		want = append(want, n^99)
	}
	runStorage(t, src, out, in, want)
}

func TestTailBarriers(t *testing.T) {
	for _, which := range []string{"same", "different", "target", "hot"} {
		var a Asm
		var hot hotSet
		if which == "target" {
			a.Jump("JZ", "first.1")
		}
		if which == "hot" {
			hot = hotSet{"first"}
		}
		for _, name := range []string{"first", "second"} {
			a.Label(name)
			a.Emit("MOVDD", 8, 9)
			a.Label(name + ".1")
			end := "finish"
			if which == "different" && name == "first" {
				end = "other"
			}
			a.Jump("JMP", end)
			a.Label("@end." + name)
		}
		a.Label("finish")
		a.Emit("RET")
		a.Label("other")
		a.Emit("RET")
		foldTails(&a, hot)
		_, labels, lst, err := a.Build()
		if err != nil || strings.Contains(lst, "JMP @tail.") != (which == "same") {
			t.Fatal(which, err, lst)
		}
		if which == "same" && labels["first.1"] != labels["first"] || which != "same" && labels["first.1"] != 3+labels["first"] {
			t.Fatal(which, labels, lst)
		}
	}
}

func TestTailCallTarget(t *testing.T) {
	var a Asm
	a.Jump("JZ", "done")
	a.Jump("LCALL", "callee")
	a.Label("done")
	a.Emit("RET")
	a.Label("callee")
	a.Emit("RET")
	foldTails(&a, nil)
	_, _, lst, err := a.Build()
	if err != nil || !strings.Contains(lst, "LCALL callee") {
		t.Fatal(err, lst)
	}
}

func TestShareGuardedTail(t *testing.T) {
	for _, tc := range []string{"local", "cold", "other", "far", "entry", "fallthrough"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			a.sourceLabel("first")
			a.Jump("LCALL", "exit")
			a.Emit("RET")
			if tc == "far" {
				for range 128 {
					a.Emit("NOP")
				}
			}
			a.Jump("JNC", "continue")
			a.sourceLabel("second")
			target := "exit"
			if tc == "other" {
				target = "other"
			}
			a.Jump("LCALL", target)
			a.nodes[len(a.nodes)-1].localCode = tc != "cold"
			a.Emit("RET")
			if tc == "fallthrough" {
				a.Emit("NOP")
			}
			a.Label("continue")
			a.Emit("RET")
			targets := map[string]bool{"continue": true, "second": tc == "entry"}
			nodes := tailCalls(a.nodes, targets)
			shared := nodes[2].op == opJC && nodes[2].label == "first" && targets["first"]
			if shared != (tc == "local") {
				t.Fatal(nodes)
			}
		})
	}
}
