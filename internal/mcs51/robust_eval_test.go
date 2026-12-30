package mcs51

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestRobustEvaluation(t *testing.T) {
	for _, call := range []string{"calc(17,42)", "calc(x,42)", "calc(x,y)", "fp(x,y)"} {
		src := fmt.Sprintf(`
 typedef unsigned char byte;
 volatile byte x,y,answer;
 byte calc(byte a,byte b){
 byte v[4]={1,a};
 byte *p=v+1,*q=&v[1];
 for(byte i=0;i<3;i++){*p+=b; if(*q==0)return i;}
 return v[1]+v[2];
 }
 void main(void){
 byte (*fp)(byte,byte)=calc;
 answer=%s;
 }`, call)
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		q, err := p.Evaluate()
		if err != nil {
			t.Fatal(err)
		}
		if (len(q.Funcs) == 1) != (call == "calc(17,42)") {
			t.Fatalf("unexpected residual functions for %s: %d", call, len(q.Funcs))
		}
		m := buildTestImage(t, src)
		for input := range 256 {
			a, b := byte(input), byte(42)
			if input == 0 {
				a = 17
			}
			if call == "calc(17,42)" {
				a = 17
			}
			if input > 0 && (call == "calc(x,y)" || call == "fp(x,y)") {
				b = byte(input*37 + 1)
				if input%4 == 0 {
					b = byte(256 - input)
				}
			}
			m.start()
			m.write("x", uint64(a))
			m.write("y", uint64(b))
			m.until("@halt")
			want := a + 3*b
			for i := byte(1); i <= 3; i++ {
				if a+i*b == 0 {
					want = i - 1
					break
				}
			}
			if got := m.read("answer"); got != uint64(want) {
				t.Fatalf("%s (%d,%d) got %d want %d", call, a, b, got, want)
			}
		}
	}
}

func TestRobustRollback(t *testing.T) {
	const src = `
 volatile unsigned char sensor,observed,after;
 unsigned char step(unsigned char v,unsigned char live){
 unsigned char tmp[2]={v}; tmp[0]+=3;
 if(live)tmp[0]+=sensor;
 return tmp[0];
 }
 void main(void){observed=step(7,1);unsigned char known=step(9,0);after=known;
 __djnz51_metadata("test",0,0,"constant",known);}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		q, err := p.Evaluate()
		if err != nil {
			t.Fatal(err)
		}
		if len(q.Metadata) != 1 || q.Metadata[0].Value != "12" || len(p.Metadata) != 0 {
			t.Fatal(q.Metadata)
		}
		calls := 0
		for _, f := range q.Funcs {
			if f.Name == "main" {
				for _, i := range f.Code {
					if i.Op == ir.OpCall {
						calls++
					}
				}
			}
		}
		if calls != 1 {
			t.Fatalf("expected one residual call, found %d", calls)
		}
	}
	m := buildTestImage(t, src)
	for _, v := range []uint64{0, 17, 255} {
		m.start()
		m.write("sensor", v)
		m.until("@halt")
		if m.read("observed") != (10+v)&255 || m.read("after") != 12 {
			t.Fatal(v)
		}
	}
}

type readyBus struct {
	boardBus
	delay, reads int
}

func (b *readyBus) ReadSFR(a, v byte) byte {
	if a == 0xa9 {
		b.reads++
		if b.reads > b.delay {
			return v | 128
		}
		return v & 127
	}
	return v
}
func (b *readyBus) WriteSFR(a, old, v byte) {
	if a == 0xa9 || a == 0x8d {
		b.boardBus = append(b.boardBus, [2]byte{a, v})
		return
	}
	b.boardBus.WriteSFR(a, old, v)
}

func TestRobustBoard(t *testing.T) {
	// Adjacent QFN20 pads in logical port order. Timer rates divide 12 MHz exactly.
	pads := []int{2, 1, 20, 19}
	for i, rate := range []int{60000, 100000, 120000} {
		src := fmt.Sprintf(`#include <board/config.h>
 #include <board/timer.h>
 static const struct board_config run={.package=PACKAGE_QFN20,.pins={[%d]=SMB0_SDA,[%d]=SMB0_SCL},.smbus={SMBUS_MASTER,TIMER2_LOW}};
 void main(void){clock_select(0);TH1=timer1_plan(12000000UL,%dUL,0);board_apply(&run);}`, pads[i], pads[i+1], rate)
		out, err := compileSerialSource(t, src)
		if err != nil {
			t.Fatal(err)
		}
		fields := map[string]string{}
		for _, f := range out.Map.Metadata {
			if f.Schema == "sb1.pin.v1" && f.Group == "0" {
				fields[f.Item+"."+f.Field] = f.Value
			}
		}
		for j, pad := range pads {
			role, skip := "0", "1"
			if j == i || j == i+1 {
				role, skip = strconv.Itoa(4+j-i), "0"
			}
			key := strconv.Itoa(pad)
			if fields[key+".role"] != role || fields[key+".skip"] != skip {
				t.Fatal(pad, fields)
			}
		}
		for _, delay := range []int{0, 7} {
			bus := &readyBus{delay: delay}
			c := atomicCPU(out)
			c.Target = out.Map.Target
			c.Bus = bus
			c.Reset()
			c.SetDirect(0xc1, 0x18)
			m := imageMachine{t: t, out: out, cpu: *c}
			m.until("@halt")
			want := boardBus{{0xa9, 0}, {0x8d, byte(256 - 12000000/rate)}, {0xa7, 0}, {0x80, 255}, {0xa4, 0}, {0xf1, 255}, {0xd4, 255 ^ (3 << i)}, {0x90, 239}, {0xa5, 0}, {0xf2, 239}, {0xd5, 239}, {0xd5, 255}, {0xe3, 64}, {0xe1, 4}, {0xc1, 0xdb}, {0xa7, 0}}
			if bus.reads != delay+1 || !slices.Equal(bus.boardBus, want) {
				t.Fatalf("polls=%d writes=%x want %x", bus.reads, bus.boardBus, want)
			}
		}
	}
}

// Repeated arguments and different callers exercise the evaluator's memo key.
func TestRobustMemo(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned a,b,c;
 unsigned transform(unsigned x){return (x*3u)^5u;}
 unsigned wrapper(unsigned x){return transform(x);}
 void main(void){a=transform(11);b=wrapper(29);c=transform(11);}`)
	m.start()
	m.until("@halt")
	if m.read("a") != 36 || m.read("b") != 82 || m.read("c") != 36 {
		t.Fatalf("memo values %d %d %d", m.read("a"), m.read("b"), m.read("c"))
	}
}
func TestRobustStride(t *testing.T) {
	m := buildTestImage(t, `volatile unsigned char index,answer;
 volatile unsigned char rows[2][3]={{1,2,3},{4,5,6}};
 void main(void){answer=rows[index&1][1];}`)
	for i := range uint64(2) {
		m.start()
		m.write("index", i)
		m.until("@halt")
		if m.read("answer") != 2+3*i {
			t.Fatalf("row %d got %d", i, m.read("answer"))
		}
	}
}

// A constant selector should eliminate the branch and the call. The
// volatile argument is still fetched just once for both uses.
func TestRobustSpecialization(t *testing.T) {
	const src = `
 typedef unsigned char byte;
 volatile byte input,a,b;
 byte choose(byte v,byte mode){
    if(mode)return v+v;
    return v^0xa5;
 }
 void main(void){a=choose(input,1); b=choose(input,0);}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	for _, f := range q.Funcs {
		if f.Name != "main" {
			continue
		}
		for _, i := range f.Code {
			if i.Op == ir.OpCall || i.Op == ir.OpJz {
				t.Fatal("selector was not specialized", i)
			}
			if i.Op == ir.OpLoad && i.Name == "input" {
				reads++
			}
		}
	}
	if reads != 2 {
		t.Fatalf("expected two residual reads, got %d", reads)
	}
	m := buildTestImage(t, src)
	for x := range uint64(256) {
		m.start()
		m.write("input", x)
		m.until("@halt")
		if m.read("a") != 2*x&255 || m.read("b") != x^165 {
			t.Fatal(x, m.read("a"), m.read("b"))
		}
	}
}
