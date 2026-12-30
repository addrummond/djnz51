package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/place"
)

func TestCodeObjects(t *testing.T) {
	for _, tc := range []struct {
		name, decl, body string
		want             []byte
	}{
		{"float", "const float items[]={1.25f,-0.5f};", "response=items[sample!=0]>0.0f;", []byte{1, 0}},
		{"uint64", "const unsigned long long items[]={0x123456789abcdef0ULL,0xabcdef0123456789ULL};", "response=items[sample!=0]>>56;", []byte{0x12, 0xab}},
		{"union", "union U {unsigned u; unsigned char b;};const union U u={.u=0x1234};", "response=sample?u.b:u.u>>8;", []byte{0x12, 0x34}},
		{"packed", "struct S{unsigned x:5;unsigned y:9;};const struct S items[]={{1,271},{3,511}};", "response=items[sample!=0].y>>1;", []byte{135, 255}},
		{"identity", "const unsigned a[]={1,2},b[]={1,2};const unsigned *const refs[]={a,b};", "response=refs[sample!=0]==a;", []byte{1, 0}},
		{"mutable-slot", "const unsigned a[]={1,2};const unsigned *refs[]={a};", "refs[0]=&a[sample!=0];response=*refs[0];", []byte{1, 2}},
		{"words", "const unsigned words[128]={[0]=0x1234,[127]=0xabcd};", "response=words[sample]>>8;", []byte{0x12, 0xab}},
		{"records", "struct S {unsigned char a; unsigned b;}; const struct S items[2]={{1,0x1234},{2,0xabcd}};", "unsigned i=sample!=0; response=items[i].a+(items[i].b>>8);", []byte{0x13, 0xad}},
		{"local", "", "static const unsigned long items[]={0x12345678UL,0x9abcdef0UL};response=items[sample!=0]>>24;", []byte{0x12, 0x9a}},
		{"pointers", "const unsigned words[]={0x1234,0xabcd}; const unsigned *const refs[]={&words[0],&words[1]};", "response=*refs[sample!=0]>>8;", []byte{0x12, 0xab}},
		{"mixed", "[[djnz51::xdata]] unsigned char ram=47; const unsigned char val=91; const unsigned char *const refs[]={&ram,&val};", "response=*refs[sample!=0];", []byte{47, 91}},
		{"fields", "struct S {unsigned a; unsigned b;}; const struct S s={0x1234,0xabcd}; const unsigned *ptr=&s.b;", "if(sample)ptr=&s.a; response=*ptr>>8;", []byte{0xab, 0x12}},
		{"pinned-slot", "unsigned char val2=5; [[djnz51::idata]] static unsigned char *const ptr=&val2;", "*ptr+=sample;response=*ptr;", []byte{5, 132}},
		{"pinned", "[[djnz51::idata]] const unsigned char buf[]={3,5}; const volatile unsigned v=7;", "response=buf[sample!=0]+v;", []byte{10, 12}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response;" + tc.decl + `
 void main(void) {
     while(1) {
         if(command==3){while(1){}}
         ` + tc.body + `
     }
 }`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			for name := range out.Map.Placement.Locations {
				if strings.Contains(name, "items") || name == "words" || (name == "refs" && tc.name != "mutable-slot") || name == "s" || name == "val" {
					t.Fatal(name, out.Map.Placement)
				}
			}
			if tc.name == "pinned-slot" && out.Map.Locations["ptr"].Space != place.IDATA {
				t.Fatal(out.Map.Locations)
			}
			if tc.name == "pinned" && (out.Map.Locations["buf"].Space != place.IDATA || out.Map.Locations["v"].Space == place.Unspecified) {
				t.Fatal(out.Map.Locations)
			}
			runStorage(t, src, out, []byte{0, 127}, tc.want)
		})
	}
}

func TestCodePointerRelocation(t *testing.T) {
	p := irqProgram(t, `
 const unsigned words[128]={[127]=0x1234};
 const unsigned *const refs[]={&words[127],&words[128]};
 volatile unsigned char index;
 const unsigned *volatile result;
 void tick(){}
 void main(){result=refs[index];}
 `, map[int]string{1: "tick"})
	for _, trial := range []bool{true, false} {
		out, err := compileProgram(p, trial)
		if err != nil {
			t.Fatal(err)
		}
		addr := out.Map.Code["refs"]
		if addr == 0 || !trial && addr != 3 {
			t.Fatal(out.Map.Code)
		}
		for k := range 2 {
			pc := uint32(addr + 2*k)
			got := int(out.Image[pc]) | int(out.Image[pc+1])<<8
			if want := out.Map.Code["words"] + 254 + 2*k; got != want {
				t.Fatalf("refs[%d]=%x, want %x", k, got, want)
			}
		}
	}
}
