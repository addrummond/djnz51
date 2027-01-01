package mcs51

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestDenseDispatch(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			var source strings.Builder
			source.WriteString(`volatile unsigned char command, sample, response;
 void main(void) {while(1){
 if(command==3){while(1){}}
 switch(sample){`)
			for _, v := range []int{0, 3, 1, 2, 4, 5, 6, 7, 8, 9, 10, 11} {
				fmt.Fprintf(&source, "case %d:", v)
				if !shared || v == 11 {
					fmt.Fprintf(&source, "response=%d;break;\n", v+30)
				}
			}
			source.WriteString("default: response=99;break;}}}")
			src := source.String()
			p, err := ir.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			out, err := emitSearch(p, false, nil, nil, true, nil, 2)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Listing, "CJNE [12 0]") || strings.Contains(out.Listing, "JMP@A+DPTR") == shared {
				t.Fatal(out.Listing)
			}
			var inputs, want []byte
			for i := range 256 {
				inputs = append(inputs, byte(i))
				y := byte(99)
				if i < 12 {
					y = byte(i + 30)
					if shared {
						y = 41
					}
				}
				want = append(want, y)
			}
			runStorage(t, src, out, inputs, want)
		})
	}
}

func TestDenseDispatchGuards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		want  bool
	}{
		{"largest", 86, true}, {"overflow", 87, false}, {"sparse", 6, false},
		{"interior entry", 6, false}, {"live case", 6, false}, {"live default", 6, false},
		{"shared default", 6, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a Asm
			if tc.name == "interior entry" || tc.name == "shared default" {
				a.Jump("JC", "other")
			}
			a.Emit("MOVAR", 7)
			for i := range tc.count {
				if i == 2 && tc.name == "interior entry" {
					a.Label("other")
				}
				if i != 0 {
					delta := i ^ (i - 1)
					if i == 2 && tc.name == "sparse" {
						delta ^= 64
					}
					a.Emit("XRLI", delta)
				}
				a.Jump("JZ", fmt.Sprintf("case%d", i))
				a.nodes[len(a.nodes)-1].caseTest = i != 2 || tc.name != "live case"
			}
			if tc.name == "shared default" {
				a.Label("other")
			}
			a.Jump("JMP", "default")
			a.nodes[len(a.nodes)-1].caseTest = tc.name != "live default"
			b := a.switchTables()
			if (b != nil) != tc.want {
				t.Fatalf("table selected = %t", b != nil)
			}
			if tc.name == "shared default" {
				tail := b.nodes[len(b.nodes)-2:]
				if tail[0].label != "other" || tail[1].label != "default" {
					t.Fatal(tail)
				}
			}
		})
	}
}

func TestMaskedDenseDispatch(t *testing.T) {
	var src strings.Builder
	src.WriteString(`volatile unsigned char command,sample,response;
	void main(void){for(;;){
		if(command==3){for(;;){}}
		switch(sample&31){`)
	for i := 0; i < 32; i++ {
		fmt.Fprintf(&src, "case %d: response=%d;break;\n", i, i*i%256)
	}
	src.WriteString("}}}")
	out, err := Compile([]byte(src.String()), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 256 {
		inputs = append(inputs, byte(i))
		want = append(want, byte((i&31)*(i&31)))
	}
	runStorage(t, src.String(), out, inputs, want)
	if !strings.Contains(out.Listing, "JMP@A+DPTR") {
		t.Error(out.Listing)
	}
}
