package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestRobustMemory(t *testing.T) {
	for _, chip := range []string{"efm8sb10f8g", "efm8lb12f32e", "efm8lb12f64e"} {
		t.Run(chip, func(t *testing.T) {
			n, neighbor := 256, 254
			if chip != "efm8sb10f8g" {
				n, neighbor = 257, 256
			}
			m := deviceMachine(t, chip, fmt.Sprintf(`
 typedef unsigned char byte;
 [[djnz51::data]] volatile byte banks[48]={[0]=7,[24]=31,[40]=47};
 [[djnz51::idata]] volatile byte upper[80]={[0]=5};
 [[djnz51::xdata]] volatile byte farbuf[%d]={[255]=13,[%d]=15};
 void main(void){banks[23]+=banks[24]; banks[39]+=banks[40]; upper[1]=farbuf[255]+farbuf[%d];}`, n, neighbor, neighbor))
			loc := m.out.Map.Locations
			if loc["banks"].Address != 8 || loc["upper"].Address != 128 || loc["farbuf"].Address != 0 {
				t.Fatal(loc)
			}
			for _, v := range []byte{0, 255, 0x55, 0xb6} {
				for i := range m.cpu.IRAM {
					m.cpu.IRAM[i] = v
				}
				for i := range m.cpu.XRAM {
					m.cpu.XRAM[i] = v
				}
				m.start()
				if m.cpu.IRAM[8] != 7 || m.cpu.IRAM[128] != 5 || m.cpu.IRAM[129] != 0 || m.cpu.XRAM[1] != 0 || m.cpu.IRAM[255] != v {
					t.Fatal("startup or guard", v)
				}
				m.until("@halt")
				if m.cpu.IRAM[31] != 31 || m.cpu.IRAM[47] != 47 || m.cpu.IRAM[129] != 28 {
					t.Fatal("boundary", m.cpu.IRAM[:130])
				}
			}
		})
	}
}

func TestRobustSpill(t *testing.T) {
	m := deviceMachine(t, "efm8lb12f64e", `
 volatile unsigned char index,buf[8],answer;
 unsigned char readback(unsigned char i){
 volatile unsigned char local[301];
 local[256+i]=buf[i]+3;
 return local[256+i];
 }
 void main(void){buf[0]=1;buf[1]=2;buf[2]=3;buf[3]=4;buf[4]=5;buf[5]=6;buf[6]=7;buf[7]=8;
 answer=readback(index&7);}`)
	if m.out.Map.Placement.ExternalEnd < 301 || m.out.Map.Locations["buf"].Address%8 != 0 {
		t.Fatal(m.out.Map.Locations)
	}
	for i := range 8 {
		for j := range m.cpu.XRAM {
			m.cpu.XRAM[j] = 0xad
		}
		m.start()
		m.write("index", uint64(i))
		m.until("@halt")
		if m.read("answer") != uint64(i+4) {
			t.Fatal(i)
		}
	}
}

// Use fresh candidate memos. Neither trial may observe the other's cached frames.
func TestRobustSlots(t *testing.T) {
	const src = `volatile unsigned x,y,z;void main(void){ z=(x+y)^(x-y); }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var first Output
	for _, mode := range []string{"registers", "reverse", "registers"} {
		out, err := CompileProbe(p, mode, nil)
		if err != nil {
			t.Fatal(err)
		}
		if first.Image == nil {
			first = out
		} else if maps.Equal(first.Image, out.Image) != (mode == "registers") {
			t.Fatal(mode, out.Listing)
		}
		m := &imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
		for i := range uint64(256) {
			m.start()
			m.write("x", i*257)
			m.write("y", 513)
			m.until("@halt")
			if m.read("z") != ((i*257+513)^(i*257-513))&65535 {
				t.Fatal(i)
			}
		}
	}
}

// All forms use byte objects, promoted to int for sums bounded by 512.
// The only indexing effect is sequenced before the next full expression.
type byteRewrite struct{ decl, access, call, condition, yes, no string }

func TestRobustForms(t *testing.T) {
	for id, f := range []byteRewrite{
		{"byte a[1]={x};", "a[i++]", "bump(old)", "x & 1", "2", "3"},
		{"byte a[1]={x};", "i++[a]", "(*fn)(old)", "!(x & 1)", "3", "2"},
		{"byte a[1]={x};", "*(a+i++)", "1+old", "(x & 1) && ++checks", "2", "3"},
		{"struct {byte v;} a={x};", "(i++,*(&a.v))", "old+one()", "(x & 1) || 0", "2", "3"},
		{"byte a=x;", "(i++,a)", "old+1", "x & 1", "2", "3"},
		{"byte a[1]={x};", "(i++, *((x&1)?a:&a[0]))", "bump(old)", "x & 1", "2", "3"},
	} {
		for _, delta := range []int{0, 1} {
			src := fmt.Sprintf(`
 typedef unsigned char byte;
 volatile byte input,prior,count,result,side,neighbor;
 byte one(void){return 1;}
 byte bump(byte n){return n+1;}
 void main(void){
 byte x=input,i=0,checks=0;
 byte (*fn)(byte)=bump;
 %s
 byte old=%s;
 byte val=%s;
 if(%s)val+=%s;else val+=%s;
 prior=old;count=i;side=checks;neighbor=x;result=val+%d;
 }`, f.decl, f.access, f.call, f.condition, f.yes, f.no, delta)
			m := buildTestImage(t, src)
			for x := range uint64(256) {
				m.start()
				m.write("input", x)
				m.until("@halt")
				side := uint64(0)
				if id == 2 {
					side = x & 1
				}
				for field, want := range map[string]uint64{"prior": x, "count": 1, "neighbor": x, "side": side, "result": (x + 4 - (x & 1) + uint64(delta)) & 255} {
					if got := m.read(field); got != want {
						t.Fatalf("form %d input %d delta %d %s got %d want %d", id, x, delta, field, got, want)
					}
				}
			}
		}
	}
}

// Reorder independent objects and private scalar slots only. Array members
// and ABI parameter order must stay fixed.
func TestRobustOrdering(t *testing.T) {
	const source = `
 typedef unsigned char byte;
 volatile byte first[8],second[8],x,result;
 byte f(byte n){volatile byte a=n,b=n+1; return a+b;}
 byte g(byte n){return n^42;}
 void main(void){
 first[x&7]=f(x);
 second[x&7]=g(x);
 result=first[x&7]+second[x&7];
 }`
	p, err := ir.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	var original Map
	var originalLocals map[string]int
	for _, reverse := range []bool{false, true} {
		if reverse {
			slices.Reverse(p.Funcs)
			for i := range p.Funcs {
				if p.Funcs[i].Name == "f" {
					slices.Reverse(p.Funcs[i].Locals)
				}
			}
		}
		fixed := map[string]string{"first": "DATA", "second": "DATA"}
		if reverse {
			fixed["first"] = "IDATA"
		}
		layout, slots, _, err := layout(p, fixed)
		if err != nil {
			t.Fatal(err)
		}
		out, err := CompileProbe(p, "seeded", fixed)
		if err != nil {
			t.Fatal(err)
		}
		if !reverse {
			original = out.Map
			originalLocals = slots["f"].locals
		} else if original.Code["f"] == out.Map.Code["f"] || original.Locations["first"] == out.Map.Locations["first"] || maps.Equal(originalLocals, slots["f"].locals) {
			t.Fatalf("unexercised layout variation: f %v -> %v, slots %v -> %v, first %v -> %v", original.Code["f"], out.Map.Code["f"], originalLocals, slots["f"].locals, original.Locations["first"], layout.Locations["first"])
		}
		m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
		for x := range uint64(256) {
			m.start()
			m.write("x", x)
			m.until("@halt")
			if got := m.read("result"); got != (2*x+1+(x^42))&255 {
				t.Fatalf("x=%d got %d", x, got)
			}
		}
	}
}

// The inline assembly advertises scratch registers to the caller. Keep
// a value alive across a callback that really overwrites those registers.
func TestRobustClobbers(t *testing.T) {
	m := buildTestImage(t, `
 typedef unsigned char byte;
 volatile byte x,answer;
 byte disturb(byte n){
 __asm__("MOV R2,#13\nMOV R3,#24\nMOV R4,#35\nMOV R7,#46" ::: "r2","r3","r4","r7");
 return n+3;
 }
 byte quiet(byte n){return n+5;}
 void main(void){
 byte n=x;
 byte (*fp)(byte)=(n&1)?disturb:quiet;
 byte saved=n^0x79;
 byte result=fp(n);
 answer=result+saved;
 }`)
	for x := range uint64(256) {
		m.start()
		m.write("x", x)
		m.until("@halt")
		if got := m.read("answer"); got != (x+5-2*(x&1)+(x^0x79))&255 {
			t.Fatalf("x=%d got %d", x, got)
		}
	}
}

// Both wide expressions outlive a call. The second has room to use
// either half of the storage released by the first.
func TestRobustFrameHoles(t *testing.T) {
	p, err := ir.Parse([]byte(`
 volatile unsigned long a,b;
 volatile unsigned x,y;
 unsigned fetch(void){return x+1;}
 void main(void){
 b=(a+3UL)+fetch();
 y=(x+7u)+fetch();
 }`))
	if err != nil {
		t.Fatal(err)
	}
	var first []int
	for _, reverse := range []bool{false, true} {
		memo := &searchMemo{reverseSlots: reverse}
		for _, f := range p.Funcs {
			if f.Name != "main" {
				continue
			}
			fr, _ := layoutFrame(f, memo.selection(f, nil, nil), 32, false)
			if !reverse {
				first = fr.slots
				continue
			}
			for i, v := range fr.slots {
				if v != first[i] && v >= 32 && v < 128 && first[i] >= 32 && first[i] < 128 {
					for _, mode := range []string{"registers", "reverse"} {
						out, err := CompileProbe(p, mode, nil)
						if err != nil {
							t.Fatal(err)
						}
						m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
						m.start()
						m.write("a", 0xffff)
						m.write("x", 257)
						m.until("@halt")
						if m.read("b") != 65796 || m.read("y") != 522 {
							t.Fatal(mode, m.read("b"), m.read("y"))
						}
					}
					return
				}
			}
			t.Fatalf("no alternative temporary slot: %v vs %v", first, fr.slots)
		}
	}
	t.Fatal("missing main")
}
