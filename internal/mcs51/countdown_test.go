package mcs51

import (
	"bytes"
	"maps"
	"strings"
	"testing"
)

func TestCountdownImages(t *testing.T) {
	var reference map[uint32]byte
	for _, loop := range []string{
		"for(unsigned char i=0;i<100;++i)x=42;",
		"for(unsigned char i=100;i;--i)x=42;",
		"unsigned char i=100;do{x=42;}while(--i);",
		"for(int i=0;i<100;++i)x=42;",
		"for(long i=-100;i<100;i+=2)x=42;",
		"int i=100;while(i--)x=42;",
		"int i=0;again:x=42;if(++i<100)goto again;",
		"int i=0;top:if(i>=100)goto done;x=42;++i;goto top;done:;",
		"int i=0;goto check;again:x=42;++i;check:if(i<100)goto again;",
	} {
		m := checkCountdown(t, loop, 100)
		if reference == nil {
			reference = m.out.Image
		}
		if !maps.Equal(reference, m.out.Image) || len(m.out.Image) != 24 || !strings.Contains(m.out.Listing, "DF FB ") {
			t.Errorf("%s\n%s", loop, m.out.Listing)
		}
	}
}

func checkCountdown(t *testing.T, loop string, n int) *imageMachine {
	t.Helper()
	m := deviceMachine(t, "efm8sb10f8g", "volatile unsigned char x; int main(void){"+loop+"return 0;}")
	m.start()
	count := 0
	m.cpu.OnWrite = func(a, v byte) {
		if int(a) == m.out.Map.Locations["x"].Address {
			if v != 42 {
				t.Fatalf("%s: wrote %d", loop, v)
			}
			count++
		}
	}
	m.until("@halt")
	if count != n {
		t.Fatalf("%s: %d writes, want %d\n%s", loop, count, n, m.out.Listing)
	}
	return m
}

func TestCountdownFlow(t *testing.T) {
	for _, tc := range []struct {
		loop     string
		n        int
		branches int
	}{
		{"for(int i=0;i<256;++i)x=42;", 256, 1},
		{"unsigned char i=0;do{x=42;}while(--i);", 256, 1},
		{"for(int i=0;i<257;++i)x=42;", 257, 0},
		{"int i=0;while(i--)x=42;", 0, 0},
		{"for(int i=0;i<10;++i){if(x)continue;x=42;}", 1, 1},
		{"int i=10;while(i--){if(x)continue;x=42;}", 1, 1},
		{"for(int i=0;i<10;++i){if(x)break;x=42;}", 1, 1},
		{"for(int i=0;i<10;++i)for(int j=0;j<20;++j)x=42;", 200, 2},
		{"for(int i=0;i<10;++i)x=42;for(long j=0;j<20;++j)x=42;", 30, 2},
	} {
		m := checkCountdown(t, tc.loop, tc.n)
		if strings.Count(m.out.Listing, " DJNZ ") != tc.branches {
			t.Errorf("%s\n%s", tc.loop, m.out.Listing)
		}
	}
}

func TestCountdownDisplacement(t *testing.T) {
	for _, tc := range []struct {
		addr, padding int
		want          []byte
	}{
		{7, 126, []byte{0xdf, 0x80}},
		{1, 127, []byte{0xd9, 2, 0x80, 3, 2, 0, 0}},
		{8, 125, []byte{0xd5, 8, 0x80}},
		{8, 126, []byte{0xd5, 8, 2, 0x80, 3, 2, 0, 0}},
	} {
		var a Asm
		a.Label("start")
		for range tc.padding {
			a.emit(opCLR_A)
		}
		a.jump(opDJNZ, "start", tc.addr)
		img, _, _, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		var got []byte
		for j := tc.padding; j < len(img); j++ {
			got = append(got, img[uint32(j)])
		}
		if !bytes.Equal(got, tc.want) {
			t.Errorf("got %x, want %x", got, tc.want)
		}
	}
}

func TestCountdownRuntimeByte(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", "volatile unsigned char n,x; int main(void){unsigned char i=n;do{x=42;}while(--i);return 0;}")
	if !strings.Contains(m.out.Listing, " DJNZ ") || strings.Count(m.out.Listing, " SJMP ") != 1 {
		t.Fatal(m.out.Listing)
	}
	for _, v := range []int{1, 2, 100, 255, 256} {
		m.cpu.OnWrite = nil
		m.start()
		m.write("n", uint64(byte(v)))
		writes := 0
		m.cpu.OnWrite = func(a, b byte) {
			if int(a) == m.out.Map.Locations["x"].Address {
				writes++
			}
		}
		m.until("@halt")
		if writes != v {
			t.Fatalf("%d writes, want %d", writes, v)
		}
	}
}
