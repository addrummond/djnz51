package mcs51

import "testing"

// These bounded probes exercise alias relationships that an optimizer must
// preserve when an indirect store, call, or second pointer argument can name
// the same byte as an earlier or later indirect load.
func TestHistoricalPointerAliasMatrix(t *testing.T) {
	t.Run("SDCC1618050-global-pointer-changed-by-call", func(t *testing.T) {
		historicalPair(t, `
 unsigned char *cursor;
 unsigned char cells[2];
 void advance(void) { ++cursor; }
 unsigned char read_after_advance(void) {
   cursor=cells;
   advance();
   return *cursor;
 }`, `
 cells[0]=x; cells[1]=y;
 result=((unsigned long)read_after_advance()<<16)|((unsigned)cells[0]<<8)|cells[1];`, func(x, y byte) uint32 {
			return uint32(y)<<16 | uint32(x)<<8 | uint32(y)
		})
	})
	t.Run("load-before-store-through-second-argument", func(t *testing.T) {
		historicalPair(t, `
 unsigned char transfer(unsigned char *readp, unsigned char *writep, unsigned char v) {
   unsigned char old=*readp;
   *writep=v;
   return old;
 }`, `
 unsigned char a=x,b=y;
 unsigned char v=(unsigned char)(x+y);
 unsigned char old=transfer(&a,(x&1)?&a:&b,v);
 result=((unsigned long)old<<16)|((unsigned)a<<8)|b;`, func(x, y byte) uint32 {
			v := x + y
			a, b := x, y
			old := a
			if x&1 != 0 {
				a = v
			} else {
				b = v
			}
			return uint32(old)<<16 | uint32(a)<<8 | uint32(b)
		})
	})
	t.Run("reload-after-call-through-alias", func(t *testing.T) {
		historicalPair(t, `
 void replace(unsigned char *p, unsigned char v) { *p=v; }
 unsigned char update(unsigned char *p, unsigned char *q, unsigned char v) {
   *p=v;
   replace(q,(unsigned char)(v+1));
   return *p;
 }`, `
 unsigned char a=x,b=y;
 unsigned char v=(unsigned char)(x^y);
 unsigned char got=update(&a,(y&1)?&a:&b,v);
 result=((unsigned long)got<<16)|((unsigned)a<<8)|b;`, func(x, y byte) uint32 {
			v := x ^ y
			a, b := v, y
			if y&1 != 0 {
				a = v + 1
			} else {
				b = v + 1
			}
			got := a
			return uint32(got)<<16 | uint32(a)<<8 | uint32(b)
		})
	})
	t.Run("two-pointer-arguments-may-alias", func(t *testing.T) {
		historicalPair(t, `
 unsigned char increment_and_read(unsigned char *p,unsigned char *q) {
   ++*p;
   return *q;
 }`, `
 unsigned char a=x,b=y;
 unsigned char got=increment_and_read(&a,(x&2)?&a:&b);
 result=((unsigned long)got<<16)|((unsigned)a<<8)|b;`, func(x, y byte) uint32 {
			a, b := x, y
			a++
			got := b
			if x&2 != 0 {
				got = a
			}
			return uint32(got)<<16 | uint32(a)<<8 | uint32(b)
		})
	})
	t.Run("pointer-to-first-member-alias", func(t *testing.T) {
		historicalPair(t, `
 struct Pair { unsigned char first, second; };
 unsigned char from_member(struct Pair *s,unsigned char *p,unsigned char v) {
   unsigned char old=s->first;
   *p=v;
   return old+s->first;
 }`, `
 struct Pair s={x,y};
 unsigned char got=from_member(&s,&s.first,(unsigned char)(x+y));
 result=((unsigned long)got<<16)|((unsigned)s.first<<8)|s.second;`, func(x, y byte) uint32 {
			v := x + y
			return uint32(x+v)<<16 | uint32(v)<<8 | uint32(y)
		})
	})
	t.Run("callee-store-followed-by-caller-load", func(t *testing.T) {
		historicalPair(t, `
 void write_selected(unsigned char *p,unsigned char *q,unsigned char v,int choose) {
   if(choose) *p=v; else *q=v;
 }`, `
 unsigned char a=x,b=y;
 unsigned char *p=(x&4)?&a:&b;
 unsigned char *q=(y&4)?&a:&b;
 write_selected(p,q,(unsigned char)(x-y),x&1);
 result=((unsigned long)*p<<16)|((unsigned)*q<<8)|a;`, func(x, y byte) uint32 {
			a, b := x, y
			pA := x&4 != 0
			qA := y&4 != 0
			v := x - y
			if x&1 != 0 {
				if pA {
					a = v
				} else {
					b = v
				}
			} else {
				if qA {
					a = v
				} else {
					b = v
				}
			}
			pv, qv := b, b
			if pA {
				pv = a
			}
			if qA {
				qv = a
			}
			return uint32(pv)<<16 | uint32(qv)<<8 | uint32(a)
		})
	})
}

// SDCC #4298 documents a parameter-form CSE bug that elides a required
// volatile load after a store. Its value is not observable in a single-threaded
// run, so this test checks that the compiled helper retains an indirect read.
func TestSDCCVolatilePointerLoadRetained(t *testing.T) {
	for name, body := range map[string]string{
		"local":  "void main(void){volatile unsigned char *p=&cell; *p=2; response=*p;}",
		"global": "volatile unsigned char *p=&cell; void main(void){ *p=2; response=*p;}",
		"member": "struct S{unsigned char pad; volatile unsigned char *p;}; void main(void){struct S s={0,&cell}; *s.p=2; response=*s.p;}",
		"parameter": `
 unsigned char readback(volatile unsigned char *p) {
   *p=2;
   return *p;
 }
 void main(void) { response=readback(&cell); }
	`} {
		t.Run(name, func(t *testing.T) { checkVolatileReadback(t, "volatile unsigned char cell,response;"+body) })
	}
}
func checkVolatileReadback(t *testing.T, src string) {
	m := buildTestImage(t, src)
	m.start()
	m.write("cell", 0)
	m.write("response", 0)
	for steps := 0; steps < 1000; steps++ {
		if m.read("cell") == 2 {
			m.write("cell", 3)
			m.until("@halt")
			if got := m.read("response"); got != 3 {
				t.Fatalf("volatile pointer read got %d after external change, want 3\n%s", got, src)
			}
			return
		}
		if err := m.cpu.Step(); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("store through volatile pointer did not occur\n%s", m.out.Listing)
}
