package mcs51

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestRuntimePointerWidths(t *testing.T) {
	for j, typ := range []string{"unsigned char", "unsigned int", "unsigned __int24", "unsigned long"} {
		t.Run(typ, func(t *testing.T) {
			src := fmt.Sprintf(`
 typedef %s T;
 volatile unsigned char command,sample,response;
 T a[3], b[3];
 T *chosen;
 T write(T *p,T n){ p[0]=n; p[1]=n+1; return p[0]+p[1]; }
 T forward(void *v,T n) { T *p = v; return write(p-1,n); }
 void main(void) {
 while(1){
 if (command==3){while(1){}}
 unsigned char x=sample;
 chosen=a+1;
 if(x&1) chosen=b+1;
 T r=forward(chosen,(T)(x*0x9f1c724bUL));
 response=(r+chosen[-1]+chosen[0]) >> ((sizeof(T)-1)*8);
 }
 }`, typ)
			p, err := ir.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			out, err := compilePlaced(p, false, map[string]string{"a": "IDATA", "b": "XDATA"})
			if err != nil {
				t.Fatal(err)
			}
			var in, want []byte
			for i := range 32 {
				x := byte(i * 13)
				in = append(in, x)
				want = append(want, byte((uint32(x)*0x9f1c724b*4+2)>>(j*8)))
			}
			runStorage(t, src, out, in, want)
		})
	}
}

func TestRuntimeRecordAlias(t *testing.T) {
	const src = `
 typedef struct { unsigned tag; unsigned __int24 n; unsigned low:3,hi:5; } State;
 volatile unsigned char command,sample,response;
 State a,b[2];
 void step(void *arg, unsigned char x) {
 State *p=arg;
 p->n+=x;
 p->low=x;
 }
 void inc(unsigned __int24 *n){*n+=256;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 State local={0x01,0xffffffUL,3,2};
 State *s=x&1?&a:&b[1];
 a.n=65535U; b[1].n=0xffffffUL;
 s->hi=9;
 step(s,x);
 step(&local,x);
 inc(&a.n);
 response=(a.n>>8)+(b[1].n>>8)+s->low+s->hi+(local.n>>16)+local.hi;
 }
 }`
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(prog, false, map[string]string{"a": "IDATA", "b": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 13, 99, 255, 0, 254}
	var want []byte
	for _, x := range inputs {
		a, b := uint32(65535), uint32(0xffffff)
		if x&1 != 0 {
			a += uint32(x)
		} else {
			b += uint32(x)
		}
		want = append(want, byte((a+256)>>8)+byte(b>>8)+(x&7)+9+byte((0xffffff+uint32(x))>>16)+2)
	}
	runStorage(t, src, out, inputs, want)
}

func TestRuntimeConstVoidPointer(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 const unsigned char rom[]={3,7,9};
 unsigned char ram[3]={4,8,10};
 unsigned char read(const void *v){
 const unsigned char *p=v;
 if(!p)return 99;
 const unsigned char *q=(const unsigned char *)v+2;
 return *(const unsigned char *)v+*(p+1)+(q-p);
 }
 void main(){while(1){
 if(command==3){while(1){}}
 const void *p=0;
 if(sample==1)p=rom;
 if(sample==2)p=ram;
 response=read(p);
 }}`
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(prog, false, map[string]string{"ram": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2}, []byte{99, 12, 14})
}
