package mcs51

import (
	"encoding/binary"
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

// Eight successive samples read the whole result, including low bytes
// returned in R0/R1 and any carry across the 32-bit boundary.
func TestLongLongArithmetic(t *testing.T) {
	const src = `
 typedef unsigned long long U;
 typedef long long S;
 volatile unsigned char command,sample,response;
 unsigned char lane;
 U x,y,z;
 U product(U a,U b){return a*b;}
 S quotient(S a,S b){return a/b;}
 void main(){
   while(1){
     if(command==3){while(1){}}
     unsigned char b=sample;
     if(!(lane&7)){
        x=((U)b<<56)|0xabcde987654321ULL;
        y=0x100000011ULL+b;
        if(lane==0)z=product(x,y);
        else if(lane==8)z=x/y;
        else if(lane==16)z=x%y;
        else if(lane==24)z=quotient((S)x,(b&1)?-(S)y:(S)y);
        else if(lane==32)z=(S)x%(S)y;
        else if(lane==40)z=(S)x/10;
        else if(lane==48)z=(S)x>>(b&63);
        else if(lane==56)z=x<<(b&63);
        else if(lane==64)z=x+y;
        else if(lane==72)z=y-x;
        else z=(x^y)|(x>>40);
     }
     response=z>>((lane&7)*8);
     if(++lane==88)lane=0;
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, b := range []byte{0, 1, 16, 32, 47, 63, 127, 128, 129, 255} {
		x, y := uint64(b)<<56|0xabcde987654321, uint64(0x100000011)+uint64(b)
		d := int64(y)
		if b&1 != 0 {
			d = -d
		}
		for _, v := range []uint64{
			x * y, x / y, x % y,
			uint64(int64(x) / d), uint64(int64(x) % int64(y)), uint64(int64(x) / 10),
			uint64(int64(x) >> (b & 63)), x << (b & 63),
			x + y, y - x, (x ^ y) | (x >> 40),
		} {
			want = binary.LittleEndian.AppendUint64(want, v)
			for range 8 {
				inputs = append(inputs, b)
			}
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestLongLongStorage(t *testing.T) {
	const src = `
 typedef unsigned long long U;
 volatile unsigned char command,sample,response;
 U a[2]={0x0123456789abcdefULL,0}, b[2]={0,0xffffffffffffffffULL};
 unsigned char lane;
 U bump(U *p,U v){*p+=v;return *p;}
 U result;
 void main(){
   while(1){
     if(command==3){while(1){}}
     unsigned char x=sample;
     if(!lane){
       U *p=(x&1)?&b[1]:a;
       result=bump(p,0xfedcba9876543210ULL+x);
     }
     response=result>>(lane*8);
     if(++lane==8)lane=0;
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
	var inputs, want []byte
	v := [2]uint64{0x0123456789abcdef, ^uint64(0)}
	for _, b := range []byte{0, 1, 128, 129, 254, 255} {
		v[b&1] += 0xfedcba9876543210 + uint64(b)
		want = binary.LittleEndian.AppendUint64(want, v[b&1])
		for range 8 {
			inputs = append(inputs, b)
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestLongLongComparison(t *testing.T) {
	const src = `
 typedef unsigned long long U;
 typedef long long S;
 volatile unsigned char command,sample,response;
 U x,y;
 void main(){
  while(1){
    if(command==3){while(1){}}
    x=(U)sample<<56;
    y=0x8000000000000000ULL;
    response=(x<y)+2*((S)x<(S)y)+4*(x==y)+8*((S)x<0)+16*(0xffffffffffffffffULL>=x)+32*(0x7fffffffffffffffLL<(S)x)+64*(x+1!=1)+128*(x>0xffffffffULL);
  }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 128, 129, 255}, []byte{17, 209, 209, 220, 216, 216})
}

func TestLongLongNarrowCall(t *testing.T) {
	const src = `
 typedef unsigned long long U;
 volatile unsigned char command,sample,response;
 unsigned char lane;
 unsigned long result;
 U mix(U x){return (x>>24)^0xfedcba9876543210ULL;}
 void main(){
    while(1){
      if(command==3){while(1){}}
      U x=(U)sample*0x0102030405060708ULL;
      result=(unsigned long)mix(x);
      response=result>>(lane*8);
      lane=(lane+1)&3;
    }
 }`
	// Retain the call so inlining cannot hide an overlapping result move.
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := emitSearch(prog, false, nil, nil, true, nil, 2*outlinePasses)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, b := range []byte{0, 1, 31, 128, 255} {
		x := uint64(b) * 0x0102030405060708
		want = binary.LittleEndian.AppendUint32(want, uint32(x>>24^0xfedcba9876543210))
		for range 4 {
			inputs = append(inputs, b)
		}
	}
	runStorage(t, src, out, inputs, want)
}

// Wrapping the mathematical upper bound can incorrectly prove that
// only the low byte is live, even when most inputs require all lanes.
func TestLongLongBounds(t *testing.T) {
	p, err := ir.Parse([]byte(`
 typedef unsigned long long U;
 volatile U x;
 U sum,product,shift;
 void main(){
    sum=x+1;
    U y=x%0x100000001ULL;
    product=y*y;
    shift=y<<32;
 }`))
	if err != nil {
		t.Fatal(err)
	}
	b := scalarBounds(p)
	for _, name := range []string{"sum", "product", "shift"} {
		if b[name] != ^bound(0) {
			t.Fatalf("%s got bound %x", name, b[name])
		}
	}
}
