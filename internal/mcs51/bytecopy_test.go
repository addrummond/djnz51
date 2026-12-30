package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestXDataCopy(t *testing.T) {
	for _, tc := range []struct {
		target             string
		size, start, count int
	}{
		{"efm8sb1", 96, 7, 67},
		{"classic", 96, 0, 95},
		{"efm8ub1", 96, 3, 44},
		{"efm8ub2", 256, 0, 256},
		{"efm8lb1", 512, 0, 64},
		{"efm8lb1", 512, 3, 509},
		{"efm8lb1", 512, 0, 512},
		{"efm8lb1", 301, 0, 64},
		{"efm8lb1", 301, 0, 301}, {"efm8lb1", 768, 0, 768},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.target, tc.count), func(t *testing.T) {
			m := deviceMachine(t, tc.target, fmt.Sprintf(`
 [[djnz51::xdata]] volatile unsigned char src[%d],dst[%d];
 void main(void){for(unsigned i=%d;i<%d;++i)dst[i]=src[i];}
 `, tc.size, tc.size, tc.start, tc.start+tc.count))
			if !strings.Contains(m.out.Listing, ".copy") || strings.Contains(m.out.Listing, "MOVX@R0A") != (tc.target == "efm8sb1") {
				t.Fatal(m.out.Listing)
			}
			m.start()
			src, dst := m.slot("src"), m.slot("dst")
			for i := range src {
				src[i] = byte(i*37 + i/256)
				dst[i] = 0xa5
			}
			before := m.cpu.Cycles
			m.until("@halt")
			for j, b := range dst {
				want := byte(0xa5)
				if j >= tc.start && j < tc.start+tc.count {
					want = byte(j*37 + j/256)
				}
				if b != want || src[j] != byte(j*37+j/256) {
					t.Fatalf("byte %d got %d want %d", j, b, want)
				}
			}
			t.Logf("flash %d stack %d cycles %d including startup %d", len(m.out.Image), m.out.Map.Stack, m.cpu.Cycles-before, m.cpu.Cycles)
		})
	}
}

func TestXDataMemcpy(t *testing.T) {
	for _, body := range []string{"memcpy(dst,src,64);", "if(memcpy(dst,src,64)!=dst)error=1;"} {
		m := deviceMachine(t, "efm8lb1", `
 #include <string.h>
 [[djnz51::xdata]] unsigned char src[512],dst[512];
 volatile unsigned char z,error;
 void main(void){src[z]=z;`+body+`z=dst[z];}`)
		if !strings.Contains(m.out.Listing, ".copy") {
			t.Fatal(m.out.Listing)
		}
		m.start()
		m.write("z", 27)
		for j := range m.slot("src") {
			m.slot("src")[j] = byte(19*j + 5)
		}
		m.until("@halt")
		if m.read("error") != 0 || m.read("z") != 27 {
			t.Fatal("bad return or result")
		}
		for j, b := range m.slot("dst") {
			want := byte(0)
			if j < 64 {
				want = byte(19*j + 5)
			}
			if j == 27 {
				want = 27
			}
			if b != want {
				t.Fatalf("dst[%d]=%d want %d", j, b, want)
			}
		}
	}
}

func TestXDataCopyGuards(t *testing.T) {
	for _, body := range []string{
		"for(unsigned i=0;i<16;i+=2)dst[i]=src[i];",
		"for(unsigned i=0;i<16;++i)dst[i]=src[15-i];",
		"for(unsigned i=0;i<16;++i){dst[i]=src[i];++ticks;}",
		"unsigned i;for(i=0;i<16;++i)dst[i]=src[i];ticks=i;",
		"for(unsigned i=0;i<ticks;++i)dst[i]=src[i];",
	} {
		m := deviceMachine(t, "efm8lb1", `
 [[djnz51::xdata]] volatile unsigned char src[16],dst[16];
 volatile unsigned char ticks;
 void main(void){`+body+`}`)
		if strings.Contains(m.out.Listing, ".copy") {
			t.Fatalf("unexpected copy selection for %s", body)
		}
	}
}
