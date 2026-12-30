package mcs51

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Each resume label has the same low byte. The yielding edge reaches
// the test with zero, while dispatch jumps to it with one.
func TestCompactContinuation(t *testing.T) {
	const src = `
 volatile unsigned char sink;
 static struct {unsigned state;} context;
 unsigned char step(unsigned char input){
   unsigned char running=1;
   switch(context.state){
    case 0: for(;;){
      sink=input+1;
      running=0; context.state=300;
      case 300: if(!running)return 1;
      sink=input+2;
      running=0; context.state=556;
      case 556: if(!running)return 1;
      sink=input+3;
      running=0; context.state=812;
      case 812: if(!running)return 1;
    }
   }
   return 0;
 }
 void main(void){for(unsigned char i=0;i<120;i++)step(i);}
 `
	for _, dev := range []string{"efm8sb10f8g", "efm8lb12f64e"} {
		m := deviceMachine(t, dev, src)
		mp := m.out.Map
		if !slices.Equal(mp.StateValues["context"], []int{0, 300, 556, 812}) || mp.StorageBytes["context"] != 1 {
			t.Fatal(mp.StateValues, mp.StorageBytes)
		}
		for name := range mp.Locations {
			if strings.HasSuffix(name, ".running") {
				t.Fatalf("yield flag still live: %s", name)
			}
		}
		m.start()
		count := 0
		m.cpu.OnWrite = func(addr, value byte) {
			if int(addr) == mp.Data["sink"] {
				if want := byte(count + count%3 + 1); value != want {
					t.Fatalf("step %d: got %d want %d", count, value, want)
				}
				count++
			}
		}
		m.until("@halt")
		if count != 120 {
			t.Fatal(count)
		}
	}
}

func TestWindowDispatch(t *testing.T) {
	for _, base := range []int{250, 300, 65516} {
		var b strings.Builder
		b.WriteString("volatile unsigned input; volatile unsigned char result; void main(void){switch(input){")
		for i := range 20 {
			fmt.Fprintf(&b, "case %dU: result=%d;break;\n", base+i, 7*i+3)
		}
		b.WriteString("default:result=99;}}")
		m := buildTestImage(t, b.String())
		if !strings.Contains(m.out.Listing, "JMP@A+DPTR") {
			t.Fatalf("base %d: %s", base, m.out.Listing)
		}
		for offset := -256; offset < 280; offset++ {
			m.start()
			m.write("input", uint64(uint16(base+offset)))
			m.until("@halt")
			want := uint64(99)
			if offset >= 0 && offset < 20 {
				want = uint64(7*offset + 3)
			}
			if got := m.read("result"); got != want {
				t.Fatalf("base %d offset %d: got %d want %d", base, offset, got, want)
			}
		}
	}
}

func TestDispatchFallthroughReturn(t *testing.T) {
	var b strings.Builder
	b.WriteString("volatile unsigned char input,result; void step(unsigned char x){switch(x){")
	for i := range 20 {
		fmt.Fprintf(&b, "case %d: result=%d;return;\n", i, i+3)
	}
	b.WriteString("}} void main(void){result=99;step(input);}")
	m := buildTestImage(t, b.String())
	if !strings.Contains(m.out.Listing, "JMP@A+DPTR") {
		t.Fatal(m.out.Listing)
	}
	for x := range 256 {
		m.start()
		m.write("input", uint64(x))
		m.until("@halt")
		want := uint64(99)
		if x < 20 {
			want = uint64(x + 3)
		}
		if got := m.read("result"); got != want {
			t.Fatalf("%d: got %d want %d", x, got, want)
		}
	}
}
