package mcs51

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestOverlayRegions(t *testing.T) {
	for _, tc := range []struct {
		space string
		n     int
	}{{"DATA", 48}, {"IDATA", 124}, {"XDATA", 1300}} {
		t.Run(tc.space, func(t *testing.T) {
			m := deviceMachine(t, "efm8ub2", fmt.Sprintf(`
 volatile unsigned idx;
 volatile unsigned char result;
 void main(void){
  {volatile unsigned char a[%d];a[idx]=17;result=a[idx];}
  {volatile unsigned char b[%d];b[idx]=25;result+=b[idx];}
 }`, tc.n, tc.n-1))
			mp := m.out.Map
			if len(mp.Overlays) != 1 || !stackFits(mp) {
				t.Fatalf("overlays %v placement %+v", mp.Overlays, mp.Placement)
			}
			for name, root := range mp.Overlays {
				a, b := mp.Placement.Locations[name], mp.Placement.Locations[root]
				if a != b || a.Space.String() != tc.space || mp.StorageBytes[root] != tc.n || mp.StorageBytes[name] != tc.n-1 {
					t.Fatalf("%v %v %v", a, b, mp.StorageBytes)
				}
			}
			m.start()
			m.write("idx", uint64(tc.n-2))
			m.until("@halt")
			if got := m.read("result"); got != 42 {
				t.Fatal(got)
			}
		})
	}
}

func TestOverlaySubranges(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned idx;
 volatile unsigned result;
 void main(void){
  volatile unsigned char a[1400], b[700], c[700];
  a[idx]=9;result=a[idx];
  b[idx]=11;c[idx]=22;result+=b[idx]+c[idx];
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 1400 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.write("idx", 699)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayCalls(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned idx;
 volatile unsigned result;
 void left(void){volatile unsigned char x[1250];x[idx]=11;result+=x[idx];}
 void right(void){volatile unsigned char y[1300];y[idx]=10;result+=y[idx];}
 void main(void){
  volatile unsigned char a[1400];a[idx]=11;result=a[idx];
  left();right();right();
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 1400 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.write("idx", 1249)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayLoopCarried(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned idx;
 volatile unsigned result;
 void main(void){
  volatile unsigned char a[700], b[700];
  a[idx]=20;
  for(unsigned char j=0;j<2;j++){result+=a[idx];b[idx]=1;result+=b[idx];}
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got < 1400 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.write("idx", 699)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayPreemption(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{
		{Name: "main", Code: []ir.Inst{{Op: ir.OpCall, Name: "child"}, {Op: ir.OpCall, Name: "other"}}},
		{Name: "child", Code: []ir.Inst{{Op: ir.OpCall, Name: "grandchild"}}},
		{Name: "low", Code: []ir.Inst{{Op: ir.OpCall, Name: "lowChild"}}},
	}, Interrupts: map[int]string{1: "low", 2: "peer", 3: "high"}, IRQPriorities: map[int]int{3: 2}}
	g := callLifetimes(p)
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"main", "grandchild", true}, {"main", "other", false}, {"child", "other", false},
		{"lowChild", "peer", false}, {"low", "high", true}, {"lowChild", "high", true}, {"main", "peer", true},
	} {
		a, b := &lifetime{owner: tc.a, live: []bool{true, false}}, &lifetime{owner: tc.b, exposed: true}
		if g.conflict(a, b) != tc.want || g.conflict(b, a) != tc.want {
			t.Errorf("%s and %s want conflict %v", tc.a, tc.b, tc.want)
		}
	}
}

func TestOverlayLoopOverwrite(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned count, result;
 void main(void){
  volatile unsigned char a[1300], b[1300];
  while(count--){
   a[1299]=7;result+=a[1299];
   b[1299]=14;result+=b[1299];
  }
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 1300 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.write("count", 2)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayInterruptBuffers(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char x,y,z,result;
 [[djnz51::interrupt(0,0)]] void low(void){
   volatile unsigned char a[600];a[599]=11;
   __asm__("MOV P1,#7");x=a[599];
 }
 [[djnz51::interrupt(1,1)]] void high(void){
   volatile unsigned char b[600];b[599]=13;y=b[599];
 }
 [[djnz51::interrupt(2,0)]] void peer(void){
   volatile unsigned char c[600];c[599]=17;z=c[599];
 }
 void main(void){
   volatile unsigned char d[600];d[599]=19;
   __asm__("MOV P1,#3");result=d[599];
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 1800 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	c := &m.cpu
	wait := func(marker byte) {
		t.Helper()
		for range 500 {
			if c.Direct(0x90) == marker {
				return
			}
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("missing P1 marker %d at %04x", marker, c.PC)
	}
	wait(3)
	// Source interrupt attributes leave IE, IP and edge triggering to firmware.
	c.SetDirect(0x88, 5)
	c.SetDirect(0xb8, 2)
	c.SetDirect(0xa8, 0x87)
	c.SetDirect(0x88, c.Direct(0x88)|2)
	wait(7)
	c.SetDirect(0x88, c.Direct(0x88)|0x20|8)
	m.until("@halt")
	for name, want := range map[string]uint64{"x": 11, "y": 13, "z": 17, "result": 19} {
		if got := m.read(name); got != want {
			t.Errorf("%s=%d want %d", name, got, want)
		}
	}
}

func TestOverlayPartialStore(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char result;
 void main(void){
  volatile unsigned char a[800], b[800];
  a[799]=17;
  b[799]=25;result=b[799];
  a[798]=7;result+=a[799];
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 1600 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayCapacityFallback(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 [[djnz51::idata]] volatile unsigned char reserved[128];
 volatile unsigned char result;
 void main(void){
  volatile unsigned char a[2048], b[125];
  a[2047]=17;result=a[2047];
  b[124]=25;result+=b[124];
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 2048 || len(m.out.Map.Overlays) == 0 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

// Compare generated programs with a host model in which all six arrays
// have independent storage. Each phase has up to three simultaneous live
// objects, with a randomized order of stores and conditional reads.
func TestOverlayRandomized(t *testing.T) {
	const seed = 51073
	rng := rand.New(rand.NewSource(seed))
	for trial := range 8 {
		var src strings.Builder
		src.WriteString("volatile unsigned char input, result; void main(void){")
		for i := range 6 {
			fmt.Fprintf(&src, "volatile unsigned char a%d[500];\n", i)
		}
		var want [256]byte
		order := rng.Perm(6)
		for _, phase := range [][]int{order[:3], order[3:]} {
			var values [6]byte
			for _, i := range phase {
				values[i] = byte(rng.Intn(255) + 1)
				fmt.Fprintf(&src, "a%d[256+input%%244]=%d;\n", i, values[i])
			}
			for _, j := range rng.Perm(3) {
				i := phase[j]
				bit := byte(1 << rng.Intn(8))
				add := byte(rng.Intn(255) + 1)
				fmt.Fprintf(&src, "if(input & %d) a%d[256+input%%244]=%d; result=(unsigned char)(result*3+a%d[256+input%%244]);\n", bit, i, add, i)
				for input := range want {
					value := values[i]
					if byte(input)&bit != 0 {
						value = add
					}
					want[input] = want[input]*3 + value
				}
			}
		}
		src.WriteString("}")
		target := []string{"efm8ub2", "efm8lb1"}[trial%2]
		m := deviceMachine(t, target, src.String())
		if end := m.out.Map.Placement.ExternalEnd; end != 1500 {
			t.Fatalf("trial %d XDATA %d", trial, end)
		}
		for _, input := range []int{0, 1, 127, 128, 243, 244, 255, rng.Intn(256)} {
			m.start()
			m.write("input", uint64(input))
			m.until("@halt")
			if got := m.read("result"); got != uint64(want[input]) {
				t.Fatalf("seed %d trial %d input %d got %d want %d\n%s", seed, trial, input, got, want[input], src.String())
			}
		}
	}
}

func TestOverlayRecordViews(t *testing.T) {
	const rec = `
 volatile unsigned result;
 union Packet { unsigned words[650]; unsigned char bytes[1300]; };
 struct Record { unsigned char prefix; unsigned char data[1299]; };
 void main(void){
  volatile union Packet u;
  volatile struct Record r;
  u.words[649]=0x1100;
  result=u.bytes[1299];
  r.prefix=5;
  r.data[1298]=20;
  result+=r.prefix+r.data[1298];
 }`
	m := deviceMachine(t, "efm8ub2", rec)
	if got := m.out.Map.Placement.ExternalEnd; got != 1300 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayEscapingAddress(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char *volatile cursor;
 volatile unsigned char result;
 void main(void){
  volatile unsigned char a[700], b[700];
  a[699]=17;cursor=&a[699];
  b[699]=25;result=b[699];
  result+=*cursor;
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got < 1400 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayAcrossSlotBoundary(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned idx,result;
 void main(void){
  volatile unsigned char a[1400], b[600], c[1000],d[1000];
  a[idx]=17;b[idx]=13;result=a[idx]+b[idx];
  c[idx]=5;d[idx]=7;result+=c[idx]+d[idx];
 }`)
	if got := m.out.Map.Placement.ExternalEnd; got != 2000 {
		t.Fatal(got, m.out.Map.Overlays)
	}
	m.start()
	m.write("idx", 599)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlaySpillLifetimes(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{
		{Name: "main", Locals: []ir.Global{{Name: "a"}, {Name: "b"}}, Code: []ir.Inst{
			{Op: ir.OpCall, Name: "child"}, {Op: ir.OpRet}}},
		{Name: "child", Locals: []ir.Global{{Name: "c"}}, Code: []ir.Inst{{Op: ir.OpRet}}},
	}}
	objects := []place.Object{{Name: "a", Size: 1}, {Name: "c", Size: 1}, {Name: "b", Size: 1}}
	members := map[string][]string{"a": {"a"}, "b": {"b"}, "c": {"c"}}
	planner := overlayPlanner{original: p}
	first := planner.plan(objects[:2], members, false)
	next := planner.plan(objects, members, false)
	if first.life["c"] == nil || next.life["c"] != first.life["c"] || next.life["a"] == first.life["a"] {
		t.Fatal("spill should reanalyze only main")
	}
	if next.aliases["b"] != "a" || next.aliases["c"] != "a" {
		t.Fatalf("unused locals should share storage: %v", next.aliases)
	}
}

func TestOverlayDescendantSites(t *testing.T) {
	call := func(name string) ir.Inst { return ir.Inst{Op: ir.OpCall, Name: name} }
	p := &ir.Program{Funcs: []ir.Func{
		{Name: "main", Code: []ir.Inst{call("diamond"), call("leaf"), call("diamond")}},
		{Name: "diamond", Code: []ir.Inst{call("left"), call("right")}},
		{Name: "left", Code: []ir.Inst{call("leaf")}},
		{Name: "right", Code: []ir.Inst{call("leaf")}},
		{Name: "leaf"},
		{Name: "irq", Code: []ir.Inst{call("right")}},
	}, Interrupts: map[int]string{0: "irq"}}
	g := callLifetimes(p)
	if g["left"].level != g["main"].level || g["right"].level != -1 || g["leaf"].level != -1 {
		t.Fatal("shared priority did not propagate to descendants")
	}
	if got := g.sitesFor("main")["leaf"]; !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("caller sites through diamond: %v", got)
	}
	if g["diamond"].sites != nil {
		t.Fatal("computed sites for an unrelated owner")
	}
	if got := g.sitesFor("diamond")["leaf"]; !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("diamond sites: %v", got)
	}
}
