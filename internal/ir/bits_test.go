package ir

import (
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

// Sample concrete values and obscure independently chosen bits. Every
// surviving proof must agree with the original concrete computation.
func TestKnownBits(t *testing.T) {
	rng := rand.New(rand.NewSource(8051))
	e := newEvaluator(&Program{})
	for typ := Byte; typ <= UlongLong; typ++ {
		width := typ.Width() * 8
		mask := uint64(1)<<width - 1
		f := &Func{Temps: []Type{typ, Uint, typ}}
		for j := 0; j < 5000; j++ {
			x, y := rng.Uint64()&mask, rng.Uint64()&mask
			obscure := func(x uint64) knownBits {
				k := rng.Uint64()
				return knownBits{mask & k &^ x, k & x}
			}
			a, b := obscure(x), obscure(y)
			check := func(op string, r knownBits, v, m uint64) {
				if r.zero&v != 0 || r.one&^v != 0 || (r.zero|r.one)&^m != 0 {
					t.Fatalf("%v %x %s %x: %+v %+v gave %+v for %x", typ, x, op, y, a, b, r, v&m)
				}
			}
			check("+", a.sum(b, false), x+y, mask)
			check("-", a.sum(b, true), x-y, mask)
			n := uint64(rng.Intn(width))
			extended := x
			if typ.Signed() && x>>(width-1) != 0 {
				extended |= ^mask
			}
			check("extend", a.resize(typ, UlongLong), extended, ^uint64(0))
			check("truncate", a.resize(typ, Byte), x, 255)
			if typ.IsByte() {
				continue
			}
			shift := func(op Operation) knownBits {
				return e.integerBits(f, Inst{Op: op, X: 0, Y: 1, Dst: 2}, []knownBits{a, exactBits(Uint, n)})
			}
			check("<<", shift(OpShl), x<<n, mask)
			right := x >> n
			if typ.Signed() {
				right = uint64(int64(extended) >> n)
			}
			check(">>", shift(OpShr), right, mask)
		}
	}
}

func TestJoinBits(t *testing.T) {
	const decl = "volatile unsigned char input, high, low; "
	for name, src := range map[string]string{
		"branches": `void main(){unsigned int x;if(input)x=0x1234;else x=0x12ab;high=x>>8;low=x;}`,
		"callers":  `void send(unsigned int x){high=x>>8;low=x;} void main(){send(0x1200u|input);send(0x12ffu-input);}`,
		"loop":     `void main(){unsigned int x=0x1200u;unsigned char i=input;while(i){x^=1;--i;}high=x>>8;low=x;}`,
		"effects":  `void main(){if(input|1)high=0x12|(input&0);else high=0xff;low=input&0;}`,
		"alias":    `void set(unsigned int *p){*p=input;}void main(){unsigned int x=1;set(&x);low=x;high=0x12|(input&0);}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := mustParseIR(t, decl+src)
			q, err := p.PropagateBits()
			if err != nil || q == p {
				t.Fatalf("missing rewrite: %v", err)
			}
			if !reflect.DeepEqual(p, mustParseIR(t, decl+src)) {
				t.Fatal("mutated original")
			}
			found := false
			for _, f := range q.Funcs {
				defs := make(map[int]Inst)
				for _, i := range f.Code {
					if i.definesTemp() {
						defs[i.Dst] = i
					}
					if i.Op == OpStore && i.Name == "high" {
						d := defs[i.X]
						found = d.Op == OpConst && d.Value == 0x12
					}
				}
			}
			if !found {
				t.Fatal("missing constant high byte")
			}
			for x := 0; x < 256; x++ {
				var want []access
				for _, prog := range []*Program{p, q} {
					m := newMachine(prog)
					m.mem["input"] = uint64(x)
					if _, err := m.run("main"); err != nil {
						t.Fatal(err)
					}
					if prog == p {
						want = m.trace
					} else if !slices.Equal(want, m.trace) {
						t.Fatalf("%d got %v want %v", x, m.trace, want)
					}
				}
			}
		})
	}
}

// The first path through a loop or call graph is insufficient to prove
// that a branch is dead. The second value differs in just one bit.
func TestJoinDisagreement(t *testing.T) {
	for _, src := range []string{
		`void send(unsigned int x){if(x==0x1201u)out=1;else out=2;}
     void main(){send(0x1200u);send(0x1201u);}`,
		`void main(){unsigned int x=0x1200u;do{if(x==0x1201u)out=1;else out=2;++x;}while(x!=0x1202u);}`,
	} {
		p := mustParseIR(t, "volatile unsigned char out;"+src)
		q, err := p.PropagateBits()
		if err != nil {
			t.Fatal(err)
		}
		m := newMachine(q)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		if want := []access{{"out", true, 2}, {"out", true, 1}}; !slices.Equal(m.trace, want) {
			t.Fatalf("got %v want %v", m.trace, want)
		}
	}
}

func TestBranchFacts(t *testing.T) {
	for name, body := range map[string]string{
		"switch":    `switch(x){case 0: ++x; break;default:x=0;} out=x;`,
		"upper":     `if(x<16u)out=(x*x)>>8;`,
		"store":     `if(x==7){x=input;out=x;}`,
		"call":      `if(x==4){set();out=x;}`,
		"truncated": `unsigned int y=256u+x; if((unsigned char)y==1)out=y>>8;`,
		"join":      `if(x==1 || x==2)out=x;`,
	} {
		t.Run(name, func(t *testing.T) {
			p := mustParseIR(t, "volatile unsigned char input,out; unsigned char x; void set(){x=input;} void main(){x=input;"+body+"}")
			q, err := p.PropagateBits()
			if err != nil {
				t.Fatal(err)
			}
			if (name == "upper" || name == "switch") && q == p {
				t.Fatal("missing branch proof")
			}
			checkTrace(t, p, q)
		})
	}
}

func TestUnsignedLoopBounds(t *testing.T) {
	p := mustParseIR(t, `volatile unsigned n, output;
	void main(void) {
		unsigned width=0, limit=n;
		while(width>limit){output=99; --width;}
		unsigned i=0;
		while(i<limit){output=i; ++i;}
	}`)
	q, err := p.PropagateBits()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range q.Funcs[0].Code {
		if i.Op == OpGt {
			t.Fatal("retained impossible unsigned comparison")
		}
	}
	m := newMachine(q)
	m.mem["n"] = 2
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.trace, []access{{"n", false, 2}, {"output", true, 0}, {"output", true, 1}}) {
		t.Fatal(m.trace)
	}
}

func TestDiscardForwardedResult(t *testing.T) {
	const src = `volatile unsigned char input, output;
	unsigned consume(void){
		unsigned count=0;
		unsigned char n=input;
		while(n){output=n;--n;++count;}
		return count+input;
	}
	unsigned forward(void){unsigned x=consume();return x;}
	void main(void){forward();`
	for _, use := range []bool{false, true} {
		end := "}"
		if use {
			end = "output=consume();}"
		}
		p := mustParseIR(t, src+end)
		q, err := p.PropagateBits()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range q.Funcs {
			if (f.Name == "forward" && f.Ret != Void) || (f.Name == "consume" && (f.Ret != Void) != use) {
				t.Fatal(f.Name, f.Ret)
			}
			if f.Name == "consume" && !use {
				for _, l := range f.Locals {
					if l.Type == Uint {
						t.Fatal("dead counter", l)
					}
				}
			}
		}
		m := newMachine(q)
		m.mem["input"] = 2
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		want := []access{{"input", false, 2}, {"output", true, 2}, {"output", true, 1}, {"input", false, 2}}
		if use {
			want = append(want, want...)
			want = append(want, access{"output", true, 4})
		}
		if !slices.Equal(m.trace, want) {
			t.Fatal(m.trace)
		}
	}
}
