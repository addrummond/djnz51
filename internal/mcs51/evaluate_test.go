package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
)

func TestEvaluateImages(t *testing.T) {
	const reg = `[[djnz51::sfr(0xa4)]] volatile unsigned char reg;
 [[djnz51::sfr(0xd4)]] volatile unsigned char skip;`
	for _, tc := range []struct{ src, direct string }{
		{`unsigned char bit(unsigned char n){return 1u<<n;}
 void main(){unsigned char m=bit(2)|bit(5);reg|=m;skip|=m;}`, "reg|=36;skip|=36;"},
		{`unsigned char push(unsigned char x,unsigned char n){return x|(1u<<n);}
 void main(){unsigned char m=0;m=push(m,2);m=push(m,5);reg=m;}`, "reg=36;"},
		{`struct plan {unsigned char x,y;};
 void push(struct plan *p, unsigned char n){p->x|=1u<<n;p->y|=1u<<n;}
 void main(){struct plan p={0}; push(&p,2);push(&p,5);reg|=p.x;skip|=p.y;}`, "reg|=36;skip|=36;"},
	} {
		out, err := Compile([]byte(reg+tc.src), false)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := Compile([]byte(reg+"void main(){"+tc.direct+"}"), false)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(out.Image, ref.Image) || out.Map.RAM != ref.Map.RAM || out.Map.Stack != ref.Map.Stack {
			t.Fatalf("got %s want %s", out.Listing, ref.Listing)
		}
	}
}

func TestEvaluateMixedMachine(t *testing.T) {
	for mode := 0; mode < 2; mode++ {
		src := fmt.Sprintf(`[[djnz51::sfr(0xa4)]] volatile unsigned char reg;
   unsigned char change(unsigned char x,unsigned char pin,unsigned char mode){
    if(mode)return x|(1u<<pin);return x&~(1u<<pin);}
   void main(){reg=change(reg,3,%d);}`, mode)
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		base, err := new(searchMemo).measureAtDepth(p, false)
		if err != nil {
			t.Fatal(err)
		}
		out, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Image) != 11 {
			t.Fatalf("unexpected update: %s", out.Listing)
		}
		for _, image := range []Output{base, out} {
			cpu := new(emu.CPU)
			for addr, b := range image.Image {
				cpu.Code[addr] = b
			}
			for x := 0; x < 256; x++ {
				cpu.Reset()
				cpu.SetDirect(0xa4, byte(x))
				for step := 0; int(cpu.PC) != image.Map.Code["@halt"]; step++ {
					if step > 200 {
						t.Fatal("did not return")
					}
					if err := cpu.Step(); err != nil {
						t.Fatal(err)
					}
				}
				if got, want := cpu.Direct(0xa4), byte(x&^8|mode<<3); got != want {
					t.Fatalf("%d mode %d: got %d want %d", x, mode, got, want)
				}
			}
		}
	}
}

func TestEvaluatedCacheEdits(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	var prev Output
	for _, v := range []int{5, 12, 17} {
		units := []ir.Unit{{Name: "main.c", Source: []byte("volatile unsigned char r; unsigned char f(unsigned char); void main(){r=f(0);r=f(r&1);}")},
			{Name: "helper.c", Source: []byte(fmt.Sprintf("const unsigned char tab[]={%d,2}; unsigned char f(unsigned char i){return tab[i];}", v))}}
		got, err := c.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		clean, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, clean)
		if maps.Equal(got.Image, prev.Image) {
			t.Fatal("stale immediate")
		}
		prev = got
	}
}

func TestEvaluatedVolatileWrites(t *testing.T) {
	out, err := Compile([]byte(`volatile unsigned char r;
 unsigned char square(unsigned char x){return x*x;}
 void main(){r=1;r=2;r=square(3);}`), false)
	if err != nil {
		t.Fatal(err)
	}
	cpu := new(emu.CPU)
	cpu.Reset()
	for addr, b := range out.Image {
		cpu.Code[addr] = b
	}
	var writes []byte
	cpu.OnWrite = func(addr, value byte) {
		if int(addr) == out.Map.Data["r"] {
			writes = append(writes, value)
		}
	}
	for j := 0; j < 50 && int(cpu.PC) != out.Map.Code["@halt"]; j++ {
		if err := cpu.Step(); err != nil {
			t.Fatal(err)
		}
	}
	// Startup zero-initializes r before entering main.
	if !slices.Equal(writes, []byte{0, 1, 2, 9}) {
		t.Fatalf("writes %v", writes)
	}
}

func TestEvaluateApplyHelper(t *testing.T) {
	const header = `struct plan {unsigned char out,skip;};
 [[djnz51::sfr(0xa4)]] volatile unsigned char reg;
 [[djnz51::sfr(0xd4)]] volatile unsigned char skip;
 void apply(const struct plan *p);`
	units := []ir.Unit{
		{Name: "source.c", Source: []byte(header + `
    void set(struct plan *p, unsigned char pin){p->out|=1u<<pin; p->skip|=1u<<pin;}
    void main(){struct plan p={0};set(&p,2);set(&p,5);apply(&p);}`)},
		{Name: "apply.c", Source: []byte(header + `
    void apply(const struct plan *p){reg|=p->out;skip|=p->skip;reg=1;reg=2;}`)},
	}
	out, err := MeasureUnits(units)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := Compile([]byte(header+"void main(){reg|=36;skip|=36;reg=1;reg=2;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(out.Image, ref.Image) {
		t.Fatalf("got %s want %s", out.Listing, ref.Listing)
	}
}

func TestEvaluatedTransferLoop(t *testing.T) {
	const src = `
  volatile unsigned char input, output;
  unsigned char buffer[6];
  void fill(const unsigned char *data,unsigned char count) {
   unsigned char i,j;
   for(i=0,j=0;i<count && j<6;++i,j+=2) {
    buffer[j]=128;
    buffer[j+1]=data[i];
   }
   output=buffer[1]+buffer[3]+buffer[5];
  }
  void main(void){
   unsigned char a[4];
   a[0]=0;a[1]=input;a[2]=input+1;a[3]=input+2;
   fill(a+1,3);
  }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	base, err := new(searchMemo).measureAtDepth(p, false)
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Image) >= len(base.Image) {
		t.Fatalf("no saving: %d vs %d", len(out.Image), len(base.Image))
	}
	for _, image := range []Output{base, out} {
		cpu := new(emu.CPU)
		for addr, b := range image.Image {
			cpu.Code[addr] = b
		}
		for x := 0; x < 256; x++ {
			cpu.Reset()
			for step := 0; int(cpu.PC) != image.Map.Code["@halt"]; step++ {
				if step > 500 {
					t.Fatal("did not return")
				}
				if int(cpu.PC) == image.Map.Code["main"] {
					cpu.IRAM[image.Map.Data["input"]] = byte(x)
				}
				if err := cpu.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if got := cpu.IRAM[image.Map.Data["output"]]; got != byte(3*x+3) {
				t.Fatalf("%d: output %d", x, got)
			}
			addr := image.Map.Data["buffer"]
			if got := cpu.IRAM[addr : addr+6]; !slices.Equal(got, []byte{128, byte(x), 128, byte(x + 1), 128, byte(x + 2)}) {
				t.Fatalf("%d: %v", x, got)
			}
		}
	}
}

func TestJoinedHighByte(t *testing.T) {
	p, err := ir.Parse([]byte(`
 [[djnz51::sfr(0xa4)]] volatile unsigned char high;
 [[djnz51::sfr(0xd4)]] volatile unsigned char low;
 [[djnz51::sfr(0x90)]] volatile unsigned char input;
 void main(){
    unsigned int x;
    if(input)x=0x1234;else x=0x12ab;
    high=x>>8;low=x;
 }`))
	if err != nil {
		t.Fatal(err)
	}
	base, err := new(searchMemo).measureAtDepth(p, false)
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Image) >= len(base.Image) {
		t.Fatalf("no savings from common high byte: %s", out.Listing)
	}
	cpu := new(emu.CPU)
	for addr, b := range out.Image {
		cpu.Code[addr] = b
	}
	for x := 0; x < 256; x++ {
		cpu.Reset()
		cpu.SetDirect(0x90, byte(x))
		for step := 0; int(cpu.PC) != out.Map.Code["@halt"]; step++ {
			if step > 100 {
				t.Fatal("did not return")
			}
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		want := uint16(0x1234)
		if x == 0 {
			want = 0x12ab
		}
		if got := uint16(cpu.Direct(0xa4))<<8 | uint16(cpu.Direct(0xd4)); got != want {
			t.Fatalf("%d got %x want %x", x, got, want)
		}
	}
}
