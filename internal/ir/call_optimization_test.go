package ir

import (
	"reflect"
	"testing"
)

func TestReturnBits(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		branch     bool
	}{
		{"byte", "return (unsigned char)x;", false},
		{"constant", "return 7;", false},
		{"two returns", "if(flag)return 42; return (unsigned char)x;", false},
		{"error", "if(flag)return -1; return (unsigned char)x;", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `volatile unsigned char flag,input,writes;
   int send(int x){ ++writes; ` + tc.body + ` }
   int relay(int x){return send(x);}
   unsigned char failed;
   void main(void){if(relay(input)==-1)failed=1;}`
			p := mustParseIR(t, src)
			q, err := p.PropagateBits()
			if err != nil {
				t.Fatal(err)
			}
			m := newMachine(q)
			branch := false
			for _, i := range m.funcs["main"].Code {
				if i.Op == OpJz {
					branch = true
				}
			}
			if branch != tc.branch {
				t.Fatalf("conditional branch = %v, want %v", branch, tc.branch)
			}
			for _, flag := range []uint64{0, 1} {
				m := newMachine(q)
				m.mem["flag"], m.mem["input"] = flag, 255
				if _, err := m.run("main"); err != nil || m.mem["writes"] != 1 || (m.mem["failed"] != 0) != (tc.branch && flag == 1) {
					t.Fatal(err, m.mem)
				}
			}
		})
	}
}

func TestByteArguments(t *testing.T) {
	const src = `volatile unsigned input;
 unsigned result;
 unsigned combine(int a, unsigned b, int c) {
  return (unsigned char)a + b + (unsigned char)c;
 }
 void main(void){result=combine(input++,0x300,0x103);}`
	p := mustParseIR(t, src)
	q := p.ByteArguments()
	if !reflect.DeepEqual(p, mustParseIR(t, src)) {
		t.Fatal("mutated original")
	}
	m := newMachine(q)
	if got := m.funcs["combine"].Params; !reflect.DeepEqual(got, []Type{Byte, Uint, Byte}) {
		t.Fatal(got)
	}
	m.mem["input"] = 0x1ff
	if _, err := m.run("main"); err != nil || m.mem["input"] != 0x200 || m.mem["result"] != 1026 {
		t.Fatal(err, m.mem)
	}
}

func TestByteArgumentExclusions(t *testing.T) {
	for _, fn := range []string{
		"unsigned read(volatile int x){return (unsigned char)x;}",
		"unsigned read(int x){return (unsigned char)x + (x>>8);}",
		"unsigned read(int x){int *p=&x;return *p;}",
		"unsigned read(int x){x+=1;return (unsigned char)x;}",
	} {
		p := mustParseIR(t, fn+" volatile unsigned input,out; void main(){out=read(input);}")
		if p.ByteArguments() != p {
			t.Fatal(fn)
		}
	}
}
