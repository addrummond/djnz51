package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestSourceRAMRegions(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 struct Pair {unsigned char a, b;};
 [[djnz51::idata]] static struct Pair pair;
 [[djnz51::data]] _Bool flag;
 [[djnz51::xdata]] unsigned char buf[4];
 void main(void) {
   [[djnz51::idata]] static unsigned char n = 1;
   while(1) {
    if (command == 3) {while(1){}}
    flag = sample;
    pair.a = sample;
    pair.b = n++;
    buf[1] = pair.a;
    __asm__("SWAP A" : "+a"(buf[1]));
    __asm__("INC %0" : "+d"(pair.b));
    response = buf[1] + pair.b + flag;
   }
 }`
	for _, trial := range []bool{false, true} {
		out, err := Compile([]byte(src), trial)
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		if len(m.RAMRegions) != 4 {
			t.Fatal(m.RAMRegions)
		}
		for name, space := range m.RAMRegions {
			if m.Placement.Locations[name].Space.String() != space {
				t.Fatal(name, space, m.Placement)
			}
		}
		if m.Locations["pair.a"].Space != place.IDATA || m.Locations["pair.b"].Address != m.Locations["pair.a"].Address+1 || m.Locations["flag"].Space != place.DATA || m.Locations["buf"].Space != place.XDATA {
			t.Fatal(m.Locations)
		}
		if !trial {
			runStorage(t, src, out, []byte{0, 1, 0x23, 0xff}, []byte{2, 20, 55, 5})
		}
	}
}

func TestRegionLinkage(t *testing.T) {
	a := ir.Unit{Name: "a.c", Source: []byte(`
 [[djnz51::xdata]] extern unsigned char x;
 [[djnz51::data]] static unsigned char y;
 void main(void){ [[djnz51::idata]] extern unsigned char z; x=y+z; }`)}
	b := ir.Unit{Name: "b.c", Source: []byte(`
 unsigned char x,z;
 [[djnz51::idata]] static unsigned char y;`)}
	for _, units := range [][]ir.Unit{{a, b}, {b, a}} {
		p, err := ir.ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		out, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		if m.Locations["x"].Space != place.XDATA || m.Locations["z"].Space != place.IDATA || m.Locations["u0.y"].Space == m.Locations["u1.y"].Space {
			t.Fatal(m)
		}
	}
	b.Source = []byte("[[djnz51::data]] unsigned char x,z;")
	if _, err := ir.ParseUnits([]ir.Unit{a, b}); err == nil || !strings.Contains(err.Error(), "conflicting RAM regions") {
		t.Fatal(err)
	}
}

func TestRegionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, msg string }{
		{"[[djnz51::data]] void main(){}", "requires a RAM object"},
		{"void main(){ [[djnz51::idata]] int x; }", "static storage duration"},
		{"[[djnz51::data]] unsigned char x[121]; void main(){}", "memory placement"},
		{"[[djnz51::idata]] unsigned char x[129]; void main(){}", "memory placement"},
		{"[[djnz51::xdata]] unsigned char x[256], y; void main(){}", "memory placement"},
	} {
		if _, err := Compile([]byte(tc.src), false); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestRequiredDataLeavesStackInUpperRAM(t *testing.T) {
	out, err := Compile([]byte(`[[djnz51::data]] volatile unsigned char buf[120];
 void main(void){buf[0]=3;}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Locations["buf"].Address != 8 || out.Map.StackBase < 128 || out.Map.Stack == 0 {
		t.Fatal(out.Map)
	}
}

func TestRegionCache(t *testing.T) {
	cache := buildCache{dir: t.TempDir()}
	for _, region := range []string{"data", "idata", "xdata", "data"} {
		src := []byte("[[djnz51::" + region + "]] volatile unsigned char x; void main(){ x=1; }")
		units := []ir.Unit{{Name: "app.c", Source: src}}
		out, err := cache.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Map.RAMRegions["x"] != strings.ToUpper(region) || out.Map.Locations["x"].Space.String() != strings.ToUpper(region) {
			t.Fatal(out.Map)
		}
		want, err := Compile(src, false)
		if err != nil {
			t.Fatal(err)
		}
		if want.Listing != out.Listing {
			t.Fatalf("cache changed listing for %s", region)
		}
	}
}

func TestRegionCompactPointer(t *testing.T) {
	const src = `
 [[djnz51::xdata]] unsigned char buf[4];
 [[djnz51::idata]] unsigned char *p;
 volatile unsigned char command,sample,response;
 void main(void) {
    while(1) {
       if(command==3){while(1){}}
       p=buf;
       *p=sample;
       response=buf[0];
    }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.Locations["p"].Space != place.IDATA || m.Locations["buf"].Space != place.XDATA || m.PointerBytes["p"] != 1 {
		t.Fatal(m)
	}
	samples := []byte{0, 1, 0xff}
	runStorage(t, src, out, samples, samples)
}
