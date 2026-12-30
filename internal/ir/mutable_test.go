package ir

import (
	"strings"
	"testing"
)

func TestMutableScalarParameters(t *testing.T) {
	p := mustParseIR(t, `
		unsigned char high;
		unsigned char low;
		unsigned int ticks;
		unsigned char clamp(unsigned char n) {
			if(n>13)n=13;
			return n++;
		}
		unsigned char swap(unsigned char n) {
			unsigned char before=n;
			n+=2;
			n--;
			++n;
			return before+n;
		}
		void wait(unsigned int ms){
			while(ms-- > 0) ++ticks;
			high=ms>>8;
		}
		void main(){ low=clamp(255)+swap(10);wait(3); }
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["low"] != 35 || m.mem["high"] != 255 || m.mem["ticks"] != 3 {
		t.Fatal(m.mem)
	}
}
func TestParameterStorage(t *testing.T) {
	p := mustParseIR(t, `
		unsigned char f(unsigned char x,unsigned char y){
			if(false)x=1;
			{ unsigned char x=0;++x; }
			y++;
			return x+y;
		}
		void main(){ f(1,2); }
	`)
	for _, l := range p.Funcs[0].Locals {
		if l.Name == formal("f", 0)+".value" {
			t.Fatal("immutable parameter uses local storage")
		}
	}
	if _, err := Parse([]byte("int f(const int n){return n--;}void main(){}")); err == nil || !strings.Contains(err.Error(), "const parameter") {
		t.Fatal(err)
	}
}

func TestMutableBoolParameter(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	unsigned char f(bool x){ unsigned char before=x; x=512; return x+before; }
	unsigned char result;
	void main(){result=f(256);}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 2 {
		t.Fatal(m.mem)
	}
}
