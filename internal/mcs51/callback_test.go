package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestCallbackDispatch(t *testing.T) {
	const src = `
 typedef unsigned (*Transform)(void *, unsigned);
 volatile unsigned char command,sample,response;
 unsigned a,b;
 unsigned inc(void *v,unsigned x){unsigned *p=v; *p+=x; return *p;}
 unsigned dec(void *v,unsigned x){unsigned *p=v; *p-=x; return *p;}
 unsigned scale(void *v,unsigned x){unsigned *p=v; *p*=x;return *p;}
 static Transform active=inc;
 unsigned apply(Transform f,void *ctx,unsigned n){
 unsigned before=n+3;
 return before+(*f)(ctx,n)+before;
 }
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 a=0x1357;b=0xfedc;
 unsigned *p=x&1?&a:&b;
 unsigned first=apply(active,p,1);
 active=x&4?scale:x&2?dec:inc;
 unsigned r=apply(active,p,x);
 response=(r>>8)+r+first+*p;
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"a": "IDATA", "b": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	prev := byte(0)
	for i := range 48 {
		x := byte(i * 71)
		inputs = append(inputs, x)
		v := uint16(0xfedc)
		if x&1 != 0 {
			v = 0x1357
		}
		change := func(which byte, n uint16) uint16 {
			if which&4 != 0 {
				v *= n
			} else if which&2 != 0 {
				v -= n
			} else {
				v += n
			}
			return v + 2*(n+3)
		}
		first := change(prev, 1)
		r := change(x, uint16(x))
		want = append(want, byte(r>>8+r+first+v))
		prev = x
	}
	runStorage(t, src, out, inputs, want)
}

func TestCallbackTable(t *testing.T) {
	const src = `
 typedef struct {unsigned value;unsigned char scale;} State;
 typedef void (*Step)(State *,unsigned char);
 volatile unsigned char command,sample,response;
 State current;
 void add(State *p,unsigned char n){p->value+=n;}
 void mul(State *p,unsigned char n){p->value*=n;}
 static const Step steps[]={add,&mul};
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 current=(State){251,3};
 steps[x&1](&current,x);
 Step f=steps[(x>>1)&1];
 f(&current,current.scale);
 response=current.value+(current.value>>8);
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"current": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 32 {
		x := byte(i * 13)
		inputs = append(inputs, x)
		v := uint16(251)
		if x&1 != 0 {
			v *= uint16(x)
		} else {
			v += uint16(x)
		}
		if x&2 != 0 {
			v *= 3
		} else {
			v += 3
		}
		want = append(want, byte(v+v>>8))
	}
	runStorage(t, src, out, inputs, want)
}

func TestCallbackFrameOverlay(t *testing.T) {
	const src = `
 typedef unsigned char (*Op)(unsigned char);
 volatile unsigned char command,sample,response;
 Op selected;
 unsigned char leaf(unsigned char x){return x+2;}
 unsigned char a(unsigned char x){return leaf(x)+x;}
 unsigned char b(unsigned char x){return leaf(x)+x+1;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char v=sample;
 selected=v&1?a:b;
 response=selected(v)+v;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.FrameBase["a"] != m.FrameBase["b"] || m.Frames["a"] == 0 || m.Frames["b"] == 0 {
		t.Fatalf("expected sibling frames to overlap: %v %v", m.FrameBase, m.Frames)
	}
	for _, target := range []string{"a", "b"} {
		path := []string{"main", "callback.selected", target, "leaf"}
		for i, caller := range path[:3] {
			if m.FrameBase[caller]+m.Frames[caller] > m.FrameBase[path[i+1]] {
				t.Fatalf("overlapping active frames on %v: %v %v", path, m.FrameBase, m.Frames)
			}
		}
	}
	if !stackFits(m) || m.Stack != 6+m.HelperStack {
		t.Fatalf("stack %d, path %v", m.Stack, m.StackPath)
	}
	runStorage(t, src, out, []byte{1, 2, 127, 254}, []byte{5, 9, 127, 253})
}
