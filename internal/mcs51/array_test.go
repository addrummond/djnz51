package mcs51

import (
	"encoding/binary"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestWideArraySpaces(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned long values[3]={1,2,3};
 void bump(unsigned long *p){ *p+=0x12345678UL; }
 void main(){
  while(true){
    if(command==3){while(true){}}
    unsigned char i=sample;
    bump(values+i);
    response=values[i]>>24;
  }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := compilePlaced(p, false, map[string]string{"values": space})
		if err != nil {
			t.Fatal(err)
		}
		runStorage(t, src, out, []byte{0, 1, 2, 0, 2, 0}, []byte{0x12, 0x12, 0x12, 0x24, 0x24, 0x36})
	}
}

const integerTypes = `typedef unsigned char uint8_t;
typedef unsigned long uint32_t;
`

func TestWideArrayAverage(t *testing.T) {
	program := integerTypes + `
 volatile unsigned char command, sample, response;
 uint32_t values[6]={0x10000003UL,0x10000001UL,0x10000002UL,14,10,11};
 uint32_t average;
 uint32_t mean(const uint32_t *p, uint8_t n){
    uint32_t sum=0;
    for(uint8_t i=0;i<n;i++) sum+=p[i];
    return sum/n;
 }
 void main(){
  while(true){
    if(command==3){while(true){}}
    unsigned char k=sample;
    if(k==0){
       average=mean(values,6);
       for(uint8_t i=0;i<6;i++) values[i]-=average;
    }
    if(k<4) response=average>>(8*k);
    else response=values[(k-4)>>2]>>(8*(k&3));
  }
 }`
	out, err := Compile([]byte(program), false)
	if err != nil {
		t.Fatal(err)
	}
	mean := uint32((0x30000006 + 35) / 6)
	want := binary.LittleEndian.AppendUint32(nil, mean)
	for _, v := range []uint32{0x10000003, 0x10000001, 0x10000002, 14, 10, 11} {
		want = binary.LittleEndian.AppendUint32(want, v-mean)
	}
	in := make([]byte, len(want))
	for i := range in {
		in[i] = byte(i)
	}
	runStorage(t, program, out, in, want)
}

// Bound both arguments by UINT32_MAX / 101. Compute the
// rounded result independently with wider host arithmetic, including
// cases where the target numerator has its high bit set.
func TestRoundedPercentageBounds(t *testing.T) {
	const limit = uint64(0xffffffff) / 101
	cases := [][2]uint64{
		{0, 0}, {1, 0}, {0, 1}, {1, 201}, {1, 200}, {1, 199},
		{9949, 10000}, {9950, 10000}, {limit, 1}, {limit, limit},
		{limit / 2, limit}, {limit - 1, limit}, {limit * 99 / 100, limit},
	}
	var src strings.Builder
	src.WriteString(integerTypes)
	src.WriteString(`
 void percentage(uint32_t value,uint32_t total,char *out){
    if(!total){out[0]=out[1]='-';return;}
    uint32_t n=(value*100UL+total/2)/total;
    if(n>=100){out[0]=out[1]='+';return;}
    out[0]='0'+n/10;
    out[1]='0'+n%10;
 }
`)
	src.WriteString("\nconst uint8_t inputs[][8]={\n")
	var in, want []byte
	for i, tc := range cases {
		spread, average := tc[0], tc[1]
		src.WriteString("{")
		for _, v := range tc {
			for shift := 0; shift < 32; shift += 8 {
				fmt.Fprintf(&src, "%d,", byte(v>>shift))
			}
		}
		src.WriteString("},\n")
		in = append(in, byte(i*2), byte(i*2+1))
		if average == 0 {
			want = append(want, '-', '-')
			continue
		}
		n := (spread*100 + average/2) / average
		if n >= 100 {
			want = append(want, '+', '+')
			continue
		}
		want = append(want, '0'+byte(n/10), '0'+byte(n%10))
	}
	src.WriteString(`};
 volatile uint8_t command,sample,response;
 char glyphs[2];
 void main(){
 while(1){
 if(command==3){while(1){}}
 uint8_t k=sample;
 if(!(k&1)){
 uint32_t spread=0,average=0;
 for(uint8_t i=4;i!=0;){
 --i;
 spread=(spread<<8)|inputs[k>>1][i];
 average=(average<<8)|inputs[k>>1][i+4];
 }
 percentage(spread,average,glyphs);
 }
 response=glyphs[k&1];
 }
 }`)
	out, err := Compile([]byte(src.String()), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src.String(), out, in, want)
}

func TestSingleElementArrayCode(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 volatile unsigned int a[1];
 unsigned char index;
 void main(void){
  while(1){
   if(command==3){while(1){}}
   a[index]=sample;
   ++a[index];
   response=a[index];
  }
 }`
	dynamic, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	fixed, err := Compile([]byte(strings.ReplaceAll(src, "[index]", "[0]")), false)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(dynamic.Image, fixed.Image) {
		t.Fatalf("dynamic index differs from zero:\n%s\n%s", dynamic.Listing, fixed.Listing)
	}
	runStorage(t, src, dynamic, []byte{0, 41, 254, 255}, []byte{1, 42, 255, 0})
}

func TestSingleRecordEndPointer(t *testing.T) {
	const src = `
 struct S {unsigned char x;unsigned int y;} a[1];
 volatile unsigned char command,sample,response;
 void main(void){
   while(1){
     if(command==3){while(1){}}
     unsigned char i=sample;
     response=(&a[i] - a)*10 + (&a[1] - a);
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1}, []byte{1, 11})
}
