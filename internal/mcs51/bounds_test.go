package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestCrossFunctionBounds(t *testing.T) {
	p, err := ir.Parse([]byte(`
	volatile unsigned char sample;
	volatile unsigned int sensor;
	unsigned int shared, widened, negative, seeded=500;
	unsigned int mask(unsigned int n){return n & 31;}
	void update(){shared=mask(sample)*3;widened=sample;seeded=sample;}
	void main(){update(); if(sample)widened=sensor;negative=(signed char)sample;}
	`))
	if err != nil {
		t.Fatal(err)
	}
	p, _ = p.FoldConstants()
	b := scalarBounds(p)
	if b["shared"] != 93 || b["widened"] != 65535 || b["negative"] != 65535 {
		t.Fatal(b)
	}
	for _, name := range []string{"sample", "sensor", "seeded"} {
		if _, ok := b[name]; ok {
			t.Fatal(name, b)
		}
	}
}

func TestNarrowArgumentArithmetic(t *testing.T) {
	const src = `
	volatile unsigned char command, sample,response;
	unsigned int x;
	unsigned int run(unsigned int v){return v / 3;}
	void main(){for(;;){
		if(command==3){for(;;){}}
		x=sample;
		response=run(x)+run(x&63);
	}}
	`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		want[k] = byte(k/3 + (k&63)/3)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestBoundedShiftAndProduct(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char lane;
	unsigned long z;
	void main(){while(1){
		if(command==3){while(1){}}
		z=((unsigned long)(65535U-sample)*sample) << (sample&1);
		response=z>>(lane*8);
		lane=(lane+1)&3;
	}}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want []byte
	for _, b := range []uint32{0, 1, 2, 127, 128, 253, 254, 255} {
		z := ((65535 - b) * b) << (b & 1)
		for k := range 4 {
			in = append(in, byte(b))
			want = append(want, byte(z>>(k*8)))
		}
	}
	runStorage(t, src, out, in, want)
}
