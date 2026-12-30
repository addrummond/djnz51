package mcs51

import (
	"bytes"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestRestrictImage(t *testing.T) {
	const src = `typedef unsigned char B;
 volatile B input, output;
 B a[2];
 B update(B *restrict p, B *restrict q) {
    B old = *p;
    *q = 7;
    return old + *p;
 }
 void main(void) {
    B x = input, i = x & 1;
    a[0] = x;
    a[1] = x + 13;
    output = update(a + i, a + (1 - i));
    output = a[0] ^ a[1];
 }`
	// Use the same cache and unit name so a qualifier-only change tests
	// the linked program key as well as the final image.
	cache := buildCache{dir: t.TempDir()}
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	check := func(s string, overlap bool) int {
		t.Helper()
		out, err := cache.measure([]ir.Unit{{Name: "update.c", Source: []byte(s)}}, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		m := imageMachine{t: t, out: out}
		m.cpu.Target = dev
		for a, v := range out.Image {
			m.cpu.Code[a] = v
		}
		for n := range 256 {
			x := byte(n)
			m.cpu.OnWrite = nil
			m.start()
			m.write("input", uint64(x))
			var got []byte
			m.cpu.OnWrite = func(a, v byte) {
				if int(a) == out.Map.Locations["output"].Address {
					got = append(got, v)
				}
			}
			m.until("@halt")
			a := [2]byte{x, x + 13}
			i := n & 1
			j := 1 - i
			if overlap {
				j = i
			}
			old := a[i]
			a[j] = 7
			if want := []byte{old + a[i], a[0] ^ a[1]}; !bytes.Equal(got, want) {
				t.Fatalf("input %d: got %v want %v", n, got, want)
			}
		}
		t.Logf("flash %d, RAM %d, stack %d", len(out.Image), out.Map.RAM, out.Map.Stack)
		return len(out.Image)
	}
	plain := strings.ReplaceAll(src, "restrict", "")
	baseline := check(plain, false)
	if n := check(src, false); n >= baseline {
		t.Fatalf("restricted image %d bytes, plain %d", n, baseline)
	}
	check(strings.Replace(plain, "(1 - i)", "i", 1), true)
}

func TestRestrictCallScopes(t *testing.T) {
	equivalentImages(t, `
 B update(B *restrict p,B *restrict q){B old=*p; *q=7; return old+*p;}`,
		`B a[2]={x,13}; B first=update(a,a+1);
 B second=update(@);
 result=((unsigned long)first<<16)|((unsigned)second<<8)|a[0];`,
		[]string{"a+1,a", "&a[1],&a[0]"}, func(x byte) uint32 { return uint32(x+x)<<16 | 14<<8 | 7 })
}
