package mcs51

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

func TestSpeedSampling(t *testing.T) {
	files := []string{"../../benchmarks/sampling.c"}
	src, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sampling.c")
	if err = os.WriteFile(path, append([]byte("[[djnz51::hot]] static unsigned char process_reading(void);\n"), src...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, trial := range []bool{false, true} {
		baseline, err := CompileFiles(files, nil, nil, trial)
		if err != nil {
			t.Fatal(err)
		}
		hot, err := CompileFiles([]string{path}, nil, nil, trial)
		if err != nil {
			t.Fatal(err)
		}
		r := hot.Map.Speed
		if r == nil || len(r.Sites) != 1 || r.DefaultBytes != len(baseline.Image) || r.Bytes != len(hot.Image) || r.ByteDelta != 1 {
			t.Fatalf("unexpected speed selection %+v", r)
		}
		site := r.Sites[0]
		if site.Shift != 3 || site.DefaultCycles != 31 || site.Cycles != 15 || site.CycleDelta != -16 || hot.Image[uint32(site.Address+5)] != 0xce {
			t.Fatalf("unexpected shift site %+v", site)
		}
		dev, _ := target.Parse("efm8sb10f8g")
		cip, err := CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev, Trial: trial})
		if err != nil {
			t.Fatal(err)
		}
		if r := cip.Map.Speed; r == nil || len(r.Sites) != 1 || r.Sites[0].DefaultCycles != 34 || r.Sites[0].Cycles != 17 {
			t.Fatalf("CIP-51 shift costs %+v", r)
		}
		again, err := CompileFiles([]string{path}, nil, nil, trial)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(hot, again) {
			t.Fatal("non-deterministic hot build")
		}
	}
}

func TestSpeedShifts(t *testing.T) {
	src := `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 volatile unsigned int word;
 unsigned char index;
 void main(void) {
    while(true) {
        if(command==3){while(true){}}
        word=sample;
        word=(word<<8)+(sample&63);
 `
	for k := range 7 {
		src += fmt.Sprintf("if(index==%d){response=word>>%d;}\n", k, k+1)
	}
	src += "++index; if(index==7){index=0;} } }"
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	base, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Funcs[0].Hot = 1
	hot, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	sites := hot.Map.Speed.Sites
	if len(sites) != 7 {
		t.Fatalf("got %+v", hot.Map.Speed)
	}
	for k, site := range sites {
		if site.Shift != k+1 || site.Cycles >= site.DefaultCycles || k > 0 && site.Address <= sites[k-1].Address {
			t.Fatalf("invalid site order or cost %v", sites)
		}
	}
	var inputs, want []byte
	for v := range 256 {
		for n := 1; n <= 7; n++ {
			inputs = append(inputs, byte(v))
			want = append(want, byte((v<<8+v&63)>>n))
		}
	}
	runStorage(t, src, base, inputs, want)
	runStorage(t, src, hot, inputs, want)
}

func TestSpeedFallback(t *testing.T) {
	for _, tc := range []struct{ source, decision string }{

		{"unsigned int x; void main(void){++x;}", "no profitable speed changes"},
	} {
		p, err := ir.Parse([]byte(tc.source))
		if err != nil {
			t.Fatal(err)
		}
		base, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		p.Funcs[0].Hot = 2
		opt, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		r := opt.Map.Speed
		if r == nil || r.Decision != tc.decision || r.ByteDelta != 0 || len(r.Sites) > 0 {
			t.Fatalf("got %+v", r)
		}
		opt.Map.Speed = nil
		if !reflect.DeepEqual(opt, base) {
			t.Fatal("fallback must preserve the default build")
		}
	}
}

func TestHotNames(t *testing.T) {
	p, err := ir.ParseUnits([]ir.Unit{
		{Name: "a.c", Source: []byte("volatile unsigned char ticks; [[djnz51::hot]] static void tick(void){ticks++;} void run(void); void main(void){tick(); run();}")},
		{Name: "b.c", Source: []byte("static void tick(void){} void run(void){tick();}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Speed.Function != "u0.tick" || out.Map.Speed.Decision != "no profitable speed changes" {
		t.Fatalf("got %+v", out.Map.Speed)
	}
}

func TestHotFunctionNamedLikeLabel(t *testing.T) {
	p, err := ir.ParseUnits([]ir.Unit{
		{Name: "a.c", Source: []byte("static unsigned int word; static unsigned char result; [[djnz51::hot]] static unsigned char hotshift(){result=word>>2;return result;} void main(){hotshift();}")},
		{Name: "b.c", Source: []byte("unsigned char other;")},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if r := out.Map.Speed; r.Function != "u0.hotshift" || len(r.Sites) != 1 {
		t.Fatalf("unexpected sites %+v", r)
	}
}

func TestJointHotBudget(t *testing.T) {
	const src = `volatile unsigned int word;
 volatile unsigned char a,b;
 [[djnz51::hot]] unsigned char first(){a=word>>2;return a+1;}
 [[djnz51::hot]] unsigned char second(){b=word>>3;return b+2;}
 void main(){first();second();}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Map.Speed
	if r == nil || len(r.Sites) != 2 || r.Sites[0].Function == r.Sites[1].Function {
		t.Fatalf("joint selection: %+v", r)
	}
	for _, site := range r.Sites {
		if site.DefaultCycles != 7+8*site.Shift+4 {
			t.Fatalf("missing shared call cost: %+v", site)
		}
	}
}

func TestSpeedLoopAndInline(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 unsigned char twice(unsigned char x){return x+x;}
 [[djnz51::hot(3)]] void main(){
   while(1) {
     if(command==3){while(1){}}
     unsigned char i,x=sample;
     for(i=0;i<4;++i){x=twice(x)+i;}
     response=x+i;
   }
 }`
	for _, scope := range []string{"function", "loop"} {
		t.Run(scope, func(t *testing.T) {
			code := src
			if scope == "loop" {
				code = strings.Replace(code, "[[djnz51::hot(3)]] void", "void", 1)
				code = strings.Replace(code, "for(i=0;", "[[djnz51::hot(3,128)]] for(i=0;", 1)
			}
			checkLoopAndInline(t, code)
		})
	}
}

func checkLoopAndInline(t *testing.T, src string) {
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, expected []byte
	for n := range 256 {
		x := byte(n)
		for k := range 4 {
			x = x + x + byte(k)
		}
		in = append(in, byte(n))
		expected = append(expected, x+4)
	}
	runStorage(t, src, out, in, expected)
	for _, kind := range []string{"loop", "inline"} {
		if !slices.ContainsFunc(out.Map.Speed.Changes, func(e ir.SpeedSite) bool { return e.Kind == kind }) {
			t.Fatalf("%s: %+v", kind, out.Map.Speed)
		}
	}
}

func TestSpeedPlacement(t *testing.T) {
	const src = `volatile unsigned char hotval[64],coldval[64],result;
 [[djnz51::hot]] unsigned char fast(){return hotval[0];}
 void main(){result=coldval[0]+coldval[1]+coldval[2]+fast();}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Locations["hotval"].Space != place.DATA || out.Map.Speed.ByteDelta <= 0 {
		t.Fatal(out.Map)
	}
}

func TestSpeedFlashCompetition(t *testing.T) {
	const src = `volatile unsigned long value,a,b;
 [[djnz51::hot(3)]] unsigned char first(){a=value>>5;return a;}
 [[djnz51::hot(2)]] unsigned char second(){b=value<<5;return b;}
 void main(){first();second();__asm__("PAD");}`
	// Trial origin leaves room for either expanded shift but not both.
	padded := strings.Replace(src, "PAD", strings.Repeat("NOP\\n", 5980), 1)
	out, err := Compile([]byte(padded), true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(out Output, name string) {
		t.Helper()
		var shifts []string
		for _, e := range out.Map.Speed.Changes {
			if e.Kind == "shift" {
				shifts = append(shifts, e.Function)
			}
		}
		if !slices.Equal(shifts, []string{name}) || !fitsFlash(out) {
			t.Fatal(out.Map.Speed)
		}
	}
	check(out, "first")
	p, err := ir.Parse([]byte(padded))
	if err != nil {
		t.Fatal(err)
	}
	base, err := new(searchMemo).measureVariant(p, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := base.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	profile := &SpeedProfile{ImageSHA256: fmt.Sprintf("%x", sha256.Sum256(encoded)), Profile: []ProfileHit{
		{uint16(base.Map.Code["first"]), 1}, {uint16(base.Map.Code["second"]), 50},
	}}
	weighted, err := (&searchMemo{profile: profile}).measureHot(p, true)
	if err != nil {
		t.Fatal(err)
	}
	check(weighted, "second")
}

func TestSpeedWideShifts(t *testing.T) {
	for _, op := range []string{"<<", ">>"} {
		for _, typ := range []string{"unsigned int", "unsigned long", "unsigned long long", "long"} {
			if op == "<<" && typ == "long" {
				continue
			}
			src := fmt.Sprintf(`volatile %s a,b; [[djnz51::hot(2)]] void main(){b=a%s5;}`, typ, op)
			hot, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			cold, err := Compile([]byte(strings.Replace(src, "[[djnz51::hot(2)]]", "", 1)), false)
			if err != nil {
				t.Fatal(err)
			}
			if typ == "unsigned long" && len(hot.Image)*100 <= 105*len(cold.Image) {
				t.Fatal("expected expansion", hot.Map.Speed)
			}
			for _, v := range []uint64{0, 1, 0x80f789abcdfe4321, ^uint64(0)} {
				run := func(out Output) (uint64, uint64) {
					var c emu.CPU
					c.Reset()
					for a, b := range out.Image {
						c.Code[a] = b
					}
					c.PC = uint16(out.Map.Code["main"])
					n := out.Map.StorageBytes["a"]
					for j := range n {
						c.IRAM[out.Map.Data["a"]+j] = byte(v >> (8 * j))
					}
					for range 2000 {
						if c.Code[c.PC] == 0x22 && c.Direct(0x81) == 7 {
							var result uint64
							for j := range n {
								result |= uint64(c.IRAM[out.Map.Data["b"]+j]) << (8 * j)
							}
							return result, c.Cycles
						}
						if err := c.Step(); err != nil {
							t.Fatal(err)
						}
					}
					t.Fatal("did not return")
					return 0, 0
				}
				want, base := run(cold)
				got, fast := run(hot)
				if got != want || fast > base {
					t.Fatalf("%s %s %x: %x/%d vs %x/%d", typ, op, v, got, fast, want, base)
				}
			}
		}
	}
}

func TestRegionShiftBudget(t *testing.T) {
	// Both operations are on one line. Only the second can use the fast shift.
	const src = `volatile unsigned int a; volatile unsigned char x,y;
 void main(){ x=a>>3; [[djnz51::hot(1,8)]] { y=a>>3; } }`
	build := func(source string, limit int) Output {
		t.Helper()
		out, err := (buildCache{}).measure([]ir.Unit{{Name: "test.c", Source: []byte(source)}}, Options{SpeedLimit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	cold := build(src, 0)
	plain := build(strings.Replace(src, "[[djnz51::hot(1,8)]]", "", 1), 3)
	if cold.Map.Speed != nil || !reflect.DeepEqual(cold.Image, plain.Image) {
		t.Fatal("size baseline changed")
	}
	fast := build(src, 3)
	r := fast.Map.Speed
	if r == nil || len(r.Changes) != 1 || len(r.Sites) != 1 || r.ByteDelta < 1 || r.ByteDelta > 8 || r.DefaultBytes != len(cold.Image) || r.Score >= r.DefaultScore {
		t.Fatalf("%+v", r)
	}
	key := r.Changes[0].Region
	if key == "" || r.Spent[key] != r.ByteDelta || r.Budgets[key] != 8 || !strings.Contains(fast.Listing, "main.0.right") {
		t.Fatal(r, fast.Listing)
	}
	for _, n := range []int{0, r.ByteDelta - 1, r.ByteDelta} {
		out := build(strings.Replace(src, "1,8", fmt.Sprintf("1,%d", n), 1), 3)
		if out.Map.Speed.ByteDelta > n || (len(out.Map.Speed.Changes) > 0) != (n == r.ByteDelta) {
			t.Fatalf("budget %d: %+v", n, out.Map.Speed)
		}
	}
}

func TestRegionPlacement(t *testing.T) {
	const src = `volatile unsigned char hotval[64],coldval[64],result;
 void main(){result=coldval[0]+coldval[1]+coldval[2];
 [[djnz51::hot]] {result=hotval[0];} }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Locations["hotval"].Space != place.DATA || !slices.ContainsFunc(out.Map.Speed.Changes, func(e ir.SpeedSite) bool { return e.Kind == "memory" }) {
		t.Fatalf("%+v", out.Map.Speed)
	}
}

func TestRegionPoll(t *testing.T) {
	const src = `[[djnz51::sfr(0x94)]] volatile unsigned int counter; volatile unsigned int start,diff;
 void main(){ unsigned int saved=start;
 if((diff=counter-saved)>=575) return;
 [[djnz51::hot(2,32)]] while(counter-saved<600);
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Map.Speed
	if len(r.Changes) != 1 || r.Changes[0].Kind != "local code" || r.Score >= r.DefaultScore || r.ByteDelta > 32 {
		t.Fatal(r)
	}
	for _, guard := range []int{574, 575} {
		for _, start := range []int{100, 65500} {
			b := &pollBus{start: start, values: []int{guard, 599, 600}}
			var c emu.CPU
			c.Reset()
			c.Bus = b
			for a, v := range out.Image {
				c.Code[a] = v
			}
			for step := 0; step < 200 && int(c.PC) != out.Map.Code["@halt"]; step++ {
				if int(c.PC) == out.Map.Code["main"] {
					a := out.Map.Data["start"]
					c.IRAM[a] = byte(start)
					c.IRAM[a+1] = byte(start >> 8)
				}
				if err := c.Step(); err != nil {
					t.Fatal(err)
				}
			}
			want := []byte{0x94, 0x95}
			if guard < 575 {
				want = slices.Repeat(want, 3)
			}
			a := out.Map.Data["diff"]
			if int(c.PC) != out.Map.Code["@halt"] || !slices.Equal(b.reads, want) || int(c.IRAM[a])+256*int(c.IRAM[a+1]) != guard {
				t.Fatalf("start %d, guard %d, reads %x, pc %x", start, guard, b.reads, c.PC)
			}
		}
	}
}

type pollBus struct {
	start  int
	values []int
	reads  []byte
}

func (b *pollBus) ReadSFR(addr, value byte) byte {
	if addr != 0x94 && addr != 0x95 {
		return value
	}
	i := min(len(b.reads)/2, len(b.values)-1)
	b.reads = append(b.reads, addr)
	return byte((b.start + b.values[i]) >> (8 * (addr - 0x94)))
}
func (*pollBus) WriteSFR(addr, old, value byte) {}

// The first edit has the best gain per byte but exceeds its own budget.
// Once the second edit pays for shared code, the first costs nothing.
func TestRetrySpeedAfterSharing(t *testing.T) {
	var singleA, joint int
	a := ir.SpeedSite{Region: "@region.a", Kind: "shift"}
	b := ir.SpeedSite{Region: "@region.b", Kind: "local code"}
	build := func(edits []ir.SpeedSite) (Output, bool) {
		if len(edits) == 1 && edits[0] == a {
			singleA++
		}
		if len(edits) == 2 {
			joint++
		}
		size, x, y := 16, 8, 4
		if slices.Contains(edits, a) {
			size, x = 20, 1
		}
		if slices.Contains(edits, b) {
			size, y = 20, 3
		}
		out := Output{regions: []regionSpan{{a.Region, 0, x}, {b.Region, 8, 8 + y}}, Image: make(map[uint32]byte, size)}
		for i := range size {
			out.Image[uint32(i)] = 0
		} // NOP
		return out, true
	}
	base, _ := build(nil)
	report := &SpeedReport{DefaultBytes: len(base.Image), Weights: map[string]int{a.Region: 1, b.Region: 1}}
	out := pickSpeed(base, report, []ir.SpeedSite{a, b}, map[string]int{a.Region: 0, b.Region: 4}, build)
	if singleA != 1 || joint != 1 {
		t.Fatalf("linked the top edit %d times alone and %d times with the other edit", singleA, joint)
	}
	if !slices.Equal(report.Changes, []ir.SpeedSite{b, a}) || report.Spent[a.Region] != 0 || report.Spent[b.Region] != 4 || len(out.Image) != 20 {
		t.Fatalf("shared edit costs: %+v", report)
	}
}

func TestWideHelperProfileBaseline(t *testing.T) {
	units := []ir.Unit{{Name: "scale.c", Source: []byte(`
        volatile unsigned int x;
        unsigned int twice(unsigned int n) { return n+n; }
        [[djnz51::hot(3)]] void main(void) {
            for (unsigned char i=0; i<4; ++i) x=twice(x);
        }`)}}
	limit := 0
	base, err := (buildCache{}).measure(units, Options{SpeedLimit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := base.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	profile := &SpeedProfile{
		Target:      base.Map.Target.Name,
		ImageSHA256: fmt.Sprintf("%x", sha256.Sum256(encoded)),
		Profile:     []ProfileHit{{PC: uint16(base.Map.Code["main"]), Hits: 7}},
	}
	fast, err := (buildCache{}).measure(units, Options{Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	if fast.Map.Speed == nil || fast.Map.Speed.DefaultBytes != len(base.Image) {
		t.Fatal("profile and speed build disagree on baseline")
	}
}

func TestWideArithmeticBudget(t *testing.T) {
	const src = `volatile unsigned long x,y,z;
    void main(void){ [[djnz51::hot(1,%d)]] {z=x*y;} }`
	for _, budget := range []int{0, 256} {
		out, err := Compile([]byte(fmt.Sprintf(src, budget)), false)
		if err != nil {
			t.Fatal(err)
		}
		r := out.Map.Speed
		if r == nil || r.ByteDelta > budget || slices.ContainsFunc(r.Changes, func(e ir.SpeedSite) bool { return e.Kind == "multiply" }) != (budget > 0) {
			t.Fatalf("budget %d, report %+v\n%s", budget, r, out.Listing)
		}
	}
}

func TestBudgetedLoopReturns(t *testing.T) {
	const src = `volatile unsigned char samples[16], stop, result;
 void main(void) {
 unsigned char x=0;
 [[djnz51::hot(3,%d)]] for(unsigned char i=0;i<16;++i){
   unsigned char v=samples[i];
   if(v==stop)return;
   x+=v;
 }
 result=x;
 }`
	for _, budget := range []int{0, 32} {
		m := buildTestImage(t, fmt.Sprintf(src, budget))
		r := m.out.Map.Speed
		if r == nil || r.ByteDelta > budget {
			t.Fatalf("budget %d: %+v", budget, r)
		}
		paired := slices.ContainsFunc(r.Changes, func(s ir.SpeedSite) bool { return s.Kind == "loop pair" && s.Trips == 16 })
		if paired != (budget == 32) {
			t.Fatalf("budget %d: %+v", budget, r)
		}
		for stop := range 17 {
			m.start()
			for i := range 16 {
				m.slot("samples")[i] = byte(i)
			}
			m.write("stop", uint64(stop))
			m.write("result", 255)
			m.until("@halt")
			want := uint64(255)
			if stop == 16 {
				want = 120
			}
			if got := m.read("result"); got != want {
				t.Fatalf("budget %d stop %d: got %d want %d", budget, stop, got, want)
			}
		}
	}
}
