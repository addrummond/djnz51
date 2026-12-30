package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestBitFieldPacking(t *testing.T) {
	const src = `
 struct Flags {
    signed delta:3;
    unsigned level:5;
    unsigned total:11, channel:5;
 };
 static_assert(sizeof(struct Flags)==3);
 struct Flags flags={0,29,1987,23};
 volatile unsigned char command,sample,response;
 void main(void){
    while(1){
       if(command==3){while(1){}}
       unsigned char x=sample;
       flags.delta=x;
       flags.level+=x;
       flags.total+=flags.delta+x;
       response=flags.level ^ flags.channel ^ flags.total ^ (flags.total>>8);
    }
 }`
	var inputs, want []byte
	level, total := 29, 1987
	for i := range 64 {
		x := i * 61 & 255
		delta := (x&7 ^ 4) - 4
		level = (level + x) & 31
		total = (total + delta + x) & 2047
		inputs = append(inputs, byte(x))
		want = append(want, byte(level^23^total^(total>>8)))
	}
	checkBitFields(t, src, "flags", inputs, want)
}

func TestBitFieldArray(t *testing.T) {
	const src = `
 struct Sample {unsigned char prefix; unsigned x:5; signed y:11;};
 struct Sample samples[2]={{70,30,-1024},{43,5,-1}};
 volatile unsigned char command,sample,response;
 void main(void) {
   while(1){
    if(command==3){while(1){}}
    unsigned char i=sample & 1;
    samples[i].x+=sample;
    ++samples[i].y;
    response=samples[i].prefix + samples[i].x + (samples[i].y>>4);
   }
 }`
	var inputs, want []byte
	prefix, x, y := [2]int{70, 43}, [2]int{30, 5}, [2]int{-1024, -1}
	for i := range 64 {
		v := i * 61 & 255
		k := v & 1
		x[k] = (x[k] + v) & 31
		y[k]++
		inputs = append(inputs, byte(v))
		want = append(want, byte(prefix[k]+x[k]+(y[k]>>4)))
	}
	checkBitFields(t, src, "samples", inputs, want)
}

func checkBitFields(t *testing.T, src, name string, inputs, want []byte) {
	t.Helper()
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(p, false, map[string]string{name: space})
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, src, out, inputs, want)
		})
	}
}
