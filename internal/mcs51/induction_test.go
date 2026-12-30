package mcs51

import (
	"bytes"
	"strings"
	"testing"
)

func TestInductionPointers(t *testing.T) {
	for _, target := range []string{"efm8ub2", "efm8lb12f64e"} {
		t.Run(target, func(t *testing.T) {
			m := deviceMachine(t, target, `
    [[djnz51::xdata]] volatile unsigned char a[360];
    volatile unsigned char result;
    int main(void){
     for(int i=0;i<64;++i)a[220+2*i]=7*i+5;
     for(int j=63;j>=0;--j)result=a[220+2*j];
     return 0;
    }`)
			m.start()
			var reads []byte
			m.cpu.OnWrite = func(a, v byte) {
				if int(a) == m.out.Map.Locations["result"].Address {
					reads = append(reads, v)
				}
			}
			m.until("@halt")
			for j, x := range m.slot("a") {
				var want byte
				if j >= 220 && j < 348 && j%2 == 0 {
					want = byte(7*((j-220)/2) + 5)
				}
				if x != want {
					t.Fatalf("a[%d]=%d want %d\n%s", j, x, want, m.out.Listing)
				}
			}
			if len(reads) != 64 {
				t.Fatal(len(reads))
			}
			for j, x := range reads {
				if x != byte(7*(63-j)+5) {
					t.Fatalf("read %d = %d", j, x)
				}
			}
			t.Logf("%d bytes, slots %v", len(m.out.Image), m.out.Map.PointerBytes)
			if !strings.Contains(m.out.Listing, " DJNZ ") {
				t.Error(m.out.Listing)
			}
		})
	}
}

func TestInductionImages(t *testing.T) {
	for _, tc := range []struct {
		body     string
		maxBytes int
	}{
		{"a[i]=42;", 32},
		{"x=a[i];", 33},
		{"x=3*i+5;", 32},
		{"a[i*2+1]=i*7+3;", 42},
		{"if(i<20)x=42;else x=13;", 27},
		{"w[i]=99;", 38},
	} {
		m := deviceMachine(t, "efm8sb10f8g", "volatile unsigned char x,a[32]; volatile int w[32]; int main(void){for(int i=0;i<16;++i){"+tc.body+"}return 0;}")
		t.Logf("%s: %d bytes, stack %d", tc.body, len(m.out.Image), m.out.Map.Stack)
		if len(m.out.Image) > tc.maxBytes || !strings.Contains(m.out.Listing, " DJNZ ") {
			t.Errorf("%s\n%s", tc.body, m.out.Listing)
		}
		m.start()
		for i := range m.slot("a") {
			m.slot("a")[i] = byte(7 * i)
		}
		m.until("@halt")
		switch tc.body {
		case "a[i]=42;":
			for _, x := range m.slot("a")[:16] {
				if x != 42 {
					t.Fatal(x)
				}
			}
		case "x=a[i];":
			if m.read("x") != 105 {
				t.Fatal(m.read("x"))
			}
		case "x=3*i+5;":
			if m.read("x") != 50 {
				t.Fatal(m.read("x"))
			}
		case "a[i*2+1]=i*7+3;":
			for i := range 16 {
				if x := m.slot("a")[2*i+1]; x != byte(7*i+3) {
					t.Fatal(i, x)
				}
			}
		case "if(i<20)x=42;else x=13;":
			if m.read("x") != 42 {
				t.Fatal(m.read("x"))
			}
		case "w[i]=99;":
			for i := range 16 {
				if w := m.slot("w"); w[2*i] != 99 || w[2*i+1] != 0 {
					t.Fatal(i, w)
				}
			}
		}
	}
}

func TestInductionSpeed(t *testing.T) {
	// Counts inform the cost even at levels where unrolling is disabled.
	var prev int64
	for _, n := range []string{"3", "9", "300"} {
		m := deviceMachine(t, "efm8sb10f8g", "volatile unsigned char x; [[djnz51::hot(1)]] void main(void){for(int i=0;i<"+n+";i++)x=1;}")
		if r := m.out.Map.Speed; r == nil || r.DefaultScore <= prev {
			t.Fatalf("%s iterations: %+v", n, r)
		} else {
			prev = r.DefaultScore
		}
	}
	m := deviceMachine(t, "efm8sb10f8g", `volatile unsigned char x,n;
 [[djnz51::hot(3)]] void main(void){for(int i=0;i<4;i++){if(n)continue;x=i;}}`)
	r := m.out.Map.Speed
	unrolled := false
	for _, change := range r.Changes {
		if change.Kind == "loop" && change.Trips == 4 {
			unrolled = true
		}
	}
	if !unrolled || r.Score >= r.DefaultScore {
		t.Fatalf("unexpected changes %+v", r)
	}
	for _, n := range []uint64{0, 1} {
		m.cpu.OnWrite = nil
		m.start()
		m.write("n", n)
		var writes []byte
		m.cpu.OnWrite = func(a, v byte) {
			if int(a) == m.out.Map.Locations["x"].Address {
				writes = append(writes, v)
			}
		}
		m.until("@halt")
		if n == 1 && len(writes) > 0 || n == 0 && !bytes.Equal(writes, []byte{0, 1, 2, 3}) {
			t.Fatalf("n=%d: %v", n, writes)
		}
	}
}
