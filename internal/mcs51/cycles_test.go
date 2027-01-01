package mcs51

import (
	"fmt"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestCycleExecution(t *testing.T) {
	for _, tc := range []struct {
		name, body, expr string
		inputs, want     []byte
	}{
		{"mutual", `unsigned b(U n,U k);
 [[djnz51::max_depth(9)]] U a(U n){if(!n)return 1;return b(n-1,2)+n;}
 unsigned b(U n,U k){if(!n)return k;return a(n-1)+k;}`, "a(sample)", []byte{0, 1, 2, 3, 8, 2}, []byte{1, 3, 5, 8, 29, 5}},
		{"callback", `typedef U (*Op)(U);
 U a(U n); Op fn=a;
 U b(U n){if(!n)return 0;return n+fn(n-1);}
 U a(U n){if(!n)return 0;return b(n-1)+n;}`, "a(sample)", []byte{1, 2, 8, 3}, []byte{1, 3, 36, 6}},
		{"anonymous callback", `typedef U (*Op)(U);U a(U);struct S{union{struct{Op table[1][2];};unsigned long alt;};};struct S s={.table={{a,a}}}; U a(U n){if(!n)return 1;return (*s.table)[n&1](n-1)+n;}`, "a(sample)", []byte{0, 1, 2, 8}, []byte{1, 2, 4, 37}},
		{"resident caller", `U b(U,U*);
 [[djnz51::max_depth(3)]] U a(U n,U *p){U x=n;if(!n)return *p;return b(n-1,&x);}
 U b(U n,U *p){return a(n,p);}`, "a(sample,0)", []byte{1, 2}, []byte{1, 1}},
		{"alias", `U a(U n,U *p){U x=n;if(!n){*p=42;return 1;} U y=a(n-1,p?p:&x);return x+y;}`, "a(sample,0)", []byte{1, 2, 8, 3}, []byte{43, 44, 71, 46}},
		{"aggregate", `typedef struct S{U a,b;} S;
 S walk(U n,S *p){S x={n,2};if(!n){p->a=17;return x;} S y=walk(n-1,p?p:&x);x.a+=y.a;return x;}`, "walk(sample,0).a", []byte{1, 2, 8, 3}, []byte{17, 18, 45, 20}},
		{"two entries", `U b(U);U a(U n){if(!n)return 0;return b(n-1)+1;} U b(U n){if(!n)return 1;return a(n-1)+1;}`, "a(sample)+b(sample)", []byte{0, 1, 2, 8}, []byte{1, 3, 5, 17}},
		{"dispatch", `typedef U (*Op)(U);
 U a(U n);U leaf(U n){return n;} Op table[2]={a,leaf};
 U a(U n){if(!n)return 1;return table[n==1](n-1)+n;}`, "a(sample)", []byte{0, 1, 2, 8}, []byte{1, 1, 3, 36}},
		{"nested", `U inner(U n){if(!n)return 1;return n+inner(n-1);}
 U outer(U n){if(!n)return inner(3);return outer(n-1)+n;}`, "outer(sample)", []byte{0, 1, 2, 8}, []byte{7, 8, 10, 43}},
		{"fib", `U a(U n){if(n<2)return n;return a(n-1)+a(n-2);}`, "a(sample)", []byte{0, 1, 2, 8, 3}, []byte{0, 1, 1, 21, 2}},
		{"deep", `U a(unsigned n){if(!n)return 0;return n+a(n-1);}`, "a(sample)", []byte{1, 2, 200, 3}, []byte{1, 3, 132, 6}},
	} {
		for _, budget := range []int{0, 512} {
			if budget == 0 && tc.name == "deep" {
				continue
			}
			t.Run(fmt.Sprintf("%s/%d", tc.name, budget), func(t *testing.T) {
				src := "typedef unsigned char U;volatile U command,sample,response;" + tc.body + `
 void main(void){for(;;){if(command==3)for(;;){}response=` + tc.expr + `;}}`
				dev, _ := target.Parse("efm8lb12f64e")
				out, err := (buildCache{}).measure([]ir.Unit{{Name: "cycle.c", Source: []byte(src)}}, Options{Target: dev, RecursionStack: budget})
				if err != nil {
					t.Fatal(err)
				}
				t.Log(len(out.Image), out.Map.RAM, out.Map.Stack, out.Map.Recursion, out.Map.Placement.DirectEnd, out.Map.Placement.ExternalEnd)
				runStorage(t, src, out, tc.inputs, tc.want)
			})
		}
	}
}

func TestCycleBounds(t *testing.T) {
	for _, tc := range []struct {
		budget, depth int
		annotation    string
	}{
		{0, 9, "[[djnz51::max_depth(9)]]"}, {512, 9, "[[djnz51::max_depth(9)]]"}, {8, 5, ""},
	} {
		src := `typedef unsigned char U;volatile U n,result;
 U b(U);
 ` + tc.annotation + ` U a(U x){if(!x)return 1;return b(x-1)+x;}
 U b(U x){if(!x)return 1;return a(x-1)+x;}
 void main(){result=a(n);for(;;){}}`
		dev, _ := target.Parse("efm8lb12f64e")
		out, err := (buildCache{}).measure([]ir.Unit{{Name: "cycle.c", Source: []byte(src)}}, Options{Target: dev, RecursionStack: tc.budget})
		if err != nil {
			t.Fatal(err)
		}
		if out.Map.Recursion["a"].Depth != tc.depth {
			t.Fatal(out.Map.Recursion)
		}
		traps := map[uint16]bool{}
		for _, s := range strings.Split(out.Listing, "\n") {
			if strings.Contains(s, "Trap: Recursion") {
				var addr uint16
				if _, err := fmt.Sscanf(s, "%x", &addr); err != nil {
					t.Fatal(err)
				}
				traps[addr] = true
			}
		}
		for _, n := range []int{tc.depth - 1, tc.depth} {
			cpu := emu.CPU{Target: dev}
			cpu.Reset()
			for k, v := range out.Image {
				cpu.Code[k] = v
			}
			for j := 0; j < 50000 && !traps[cpu.PC]; j++ {
				if int(cpu.PC) == out.Map.Code["main"] {
					cpu.IRAM[out.Map.Data["n"]] = byte(n)
				}
				if err := cpu.Step(); err != nil {
					t.Fatal(err)
				}
			}
			got := cpu.IRAM[out.Map.Data["result"]]
			if n == tc.depth && (!traps[cpu.PC] || got != 0) || n < tc.depth && (traps[cpu.PC] || int(got) != 1+n*(n+1)/2) {
				t.Fatalf("budget %d n %d trap %v result %d", tc.budget, n, traps[cpu.PC], got)
			}
		}
	}
}

func TestCycleInterrupt(t *testing.T) {
	const src = `typedef unsigned char U;
 volatile U n,response,interrupted,progress;
 U b(U);
 U a(U x){progress=x;if(!x)return 1;return b(x-1)+x;}
 U b(U x){if(!x)return 1;return a(x-1)+x;}
 void tick(){interrupted=a(4);}
 void main(){response=a(n);for(;;){} }`
	dev, _ := target.Parse("efm8lb12f64e")
	for _, budget := range []int{0, 128} {
		out, err := (buildCache{}).measure([]ir.Unit{{Name: "irq.c", Source: []byte(src)}}, Options{Target: dev, RecursionStack: budget, Interrupts: map[int]string{0: "tick"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Map.Recursion) != 2 || budget != 0 && out.Map.Placement.ExternalEnd < 2*budget {
			t.Fatal(out.Map.Recursion)
		}
		cpu := emu.CPU{Target: dev}
		cpu.Reset()
		for k, v := range out.Image {
			cpu.Code[k] = v
		}
		fired := false
		for j := 0; j < 50000; j++ {
			if int(cpu.PC) == out.Map.Code["main"] {
				cpu.IRAM[out.Map.Data["n"]] = 8
			}
			if !fired && cpu.IRAM[out.Map.Data["progress"]] == 6 {
				cpu.SetDirect(0x88, cpu.Direct(0x88)|2)
				fired = true
			}
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if !fired || cpu.IRAM[out.Map.Data["response"]] != 37 || cpu.IRAM[out.Map.Data["interrupted"]] != 11 {
			t.Fatalf("budget %d: foreground %d interrupt %d", budget, cpu.IRAM[out.Map.Data["response"]], cpu.IRAM[out.Map.Data["interrupted"]])
		}
	}
}

func TestCycleReservations(t *testing.T) {
	dev, _ := target.Parse("efm8sb1")
	const src = `volatile unsigned n;
 unsigned sum(unsigned x){if(!x)return 0;return x+sum(x-1);}
 void main(){n=sum(n);}`
	for _, tc := range []struct {
		size              int
		extra, diagnostic string
	}{
		{-1, "", "-recursion-stack"}, {257, "", "XDATA"}, {1, "", "at least 2"}, {8, "", ""},
		{256, "[[djnz51::xdata]] volatile unsigned char buf[2];", "XDATA"},
	} {
		source := src
		if tc.extra != "" {
			source = tc.extra + strings.Replace(src, "n=sum(n);", "buf[0]=sum(n);", 1)
		}
		out, err := (buildCache{}).measure([]ir.Unit{{Name: "test.c", Source: []byte(source)}}, Options{Target: dev, RecursionStack: tc.size})
		if tc.diagnostic != "" {
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Errorf("size %d: %v", tc.size, err)
			}
		} else if err != nil || out.Map.Placement.ExternalEnd != tc.size {
			t.Errorf("%d: %v %v", tc.size, out.Map.Placement, err)
		}
	}
}

func TestLargeRecursionExample(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	out, err := CompileFilesWithOptions([]string{"../../benchmarks/recursion.c"}, nil, nil, Options{Target: dev, RecursionStack: 512})
	if err != nil {
		t.Fatal(err)
	}
	limit := out.Map.Recursion["sum"]
	if limit.Depth != 257 || limit.StackBytes != 512 || limit.FrameBytes != 2 {
		t.Fatal(limit)
	}
	cpu := emu.CPU{Target: dev}
	cpu.Reset()
	for k, v := range out.Image {
		cpu.Code[k] = v
	}
	for j := 0; j < 100000; j++ {
		if err := cpu.Step(); err != nil {
			t.Fatal(err)
		}
	}
	at := out.Map.Data["result"]
	if got := int(cpu.IRAM[at]) | int(cpu.IRAM[at+1])<<8; got != 32896 {
		t.Fatalf("sum(256)=%d", got)
	}
}

func TestTailCycleAcrossUnits(t *testing.T) {
	const header = `typedef unsigned char U; U even(U); U odd(U);`
	const main = header + `
 volatile U command,sample,response;
 [[djnz51::max_depth(1)]] U even(U n){return n ? odd(n-1) : 1;}
 void main(void){for(;;){if(command==3)for(;;){}response=even(sample);}}`
	const other = `
 U odd(U n){U result;if(n)result=even(n-1);else result=0;return result;}`
	dev, _ := target.Parse("efm8lb12f64e")
	for _, budget := range []int{0, 512} {
		out, err := (buildCache{}).measure([]ir.Unit{
			{Name: "even.c", Source: []byte(main)},
			{Name: "odd.c", Source: []byte(header + other)},
		}, Options{Target: dev, RecursionStack: budget})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Map.Recursion) != 0 {
			t.Fatalf("budget %d: unexpected frames %v", budget, out.Map.Recursion)
		}
		runStorage(t, main+other, out, []byte{0, 1, 2, 127, 254, 255}, []byte{1, 0, 1, 0, 1, 0})
	}
}
