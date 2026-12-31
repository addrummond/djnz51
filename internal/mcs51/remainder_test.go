package mcs51

import (
	"os"
	"strings"
	"testing"
)

func TestFractionalStep(t *testing.T) {
	src, err := os.ReadFile("../../benchmarks/fractional_step.c")
	if err != nil {
		t.Fatal(err)
	}
	m := buildTestImage(t, string(src))
	if size := len(m.out.Image); size > 48 {
		t.Errorf("splitting a fixed-point step uses %d bytes", size)
	}
	for x := -32768; x <= 32767; x++ {
		m.start()
		m.write("motion", uint64(x))
		m.until("@halt")
		q, r := int(int16(m.read("steps"))), int(int16(m.read("residual")))
		if q != x/256 || r != x%256 {
			t.Fatalf("motion %d gave %d steps, residual %d", x, q, r)
		}
	}
}

func TestRemainderReductions(t *testing.T) {
	for _, tc := range []struct {
		name, body, instruction string
		want                    func(int) int
	}{
		{"byte mask", "response=sample%8;", "ANLI", func(x int) int { return x % 8 }},
		{"wide mask", "unsigned long a=(unsigned long)sample*65537UL; a%=131072UL;response=a+(a>>16);", "ANLI", func(x int) int { r := x * 65537 % 131072; return r + (r >> 16) }},
		{"subtract", "unsigned int a=sample*257u; a%=40000u;response=a^(a>>8);", "SUBB", func(x int) int { r := x * 257 % 40000; return r ^ (r >> 8) }},
		{"dynamic subtract", "unsigned int a=sample*257u; response=a%(33000u+sample);", "SUBB", func(x int) int { return x * 257 % (33000 + x) }},
		{"guard remainder", "response=251%(sample+1);", "DIVAB", func(x int) int { return 251 % (x + 1) }},
		{"guard quotient", "response=251/(sample+1);", "DIVAB", func(x int) int { return 251 / (x + 1) }},
		{"negative quotient", "response=((int)sample-128)/8;", "", func(x int) int { return (x - 128) / 8 }},
		{"negative divisor", "response=((int)sample-128)/-8;", "", func(x int) int { return (x - 128) / -8 }},
		{"variable quotient", "unsigned x=sample;response=4096u/(1u+(x&7));", "", func(x int) int { return 4096 / (1 + (x & 7)) }},
		{"positive quotient", "response=((int)sample*101)/512;", "", func(x int) int { return x * 101 / 512 }},
		{"negative", "response=((int)sample-128)%8;", "", func(x int) int { return (x - 128) % 8 }},
		{"negative modulus", "response=((int)sample-128)%-8;", "", func(x int) int { return (x - 128) % -8 }},
		{"runtime modulus", "int x=sample;response=(x-128)%(1+(x&7));", "", func(x int) int { return (x - 128) % (1 + (x & 7)) }},
		{"two subtractions", "response=(sample*257u)%32767u;", "", func(x int) int { return x * 257 % 32767 }},
		{"truncated dividend", "unsigned char x=sample;++x;x%=10;response=x;", "", func(x int) int { return ((x + 1) & 255) % 10 }},
		{"promoted both", "response=(sample+1)%(sample+1);", "DIVAB", func(x int) int { return 0 }},
		{"promoted variable", "response=(sample+1)%((unsigned char)(sample^215)+1);", "DIVAB", func(x int) int { return (x + 1) % ((x ^ 215) + 1) }},
		{"promoted dividend", "response=(sample+1)%10;", "DIVAB", func(x int) int { return (x + 1) % 10 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response; void main(void){for(;;){if(command==3){for(;;){}}" + tc.body + "}}"
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Listing, tc.instruction) || tc.instruction == "ANLI" && strings.Contains(out.Listing, "DIVAB") {
				t.Fatal(out.Listing)
			}
			var in, want [256]byte
			for j := range in {
				in[j] = byte(j)
				want[j] = byte(tc.want(j))
			}
			runStorage(t, src, out, in[:], want[:])
		})
	}
}

func TestRemainderCounters(t *testing.T) {
	for _, body := range []string{"++v;v%=10;", "v=(v+1)%10;", "++v;v%=sample+1;"} {
		src := "volatile unsigned char command,sample,response; void main(void){static unsigned char v;for(;;){if(command==3){for(;;){}}" + body + "response=v;}}"
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		dynamic := strings.Contains(body, "sample")
		if strings.Contains(out.Listing, "DIVAB") != dynamic || !dynamic && !strings.Contains(out.Listing, "CJNE") {
			t.Fatal(body, out.Listing)
		}
		in := []byte{255, 255, 255, 255, 255, 255, 4, 0, 3, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255}
		var want []byte
		v := 0
		for _, limit := range in {
			n := 10
			if dynamic {
				n = int(limit) + 1
			}
			v = (v + 1) % n
			want = append(want, byte(v))
		}
		runStorage(t, src, out, in, want)
	}
}
