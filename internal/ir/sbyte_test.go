package ir

import "testing"

func TestSignedBytePromotion(t *testing.T) {
	const src = `
 typedef signed char int8_t;
 static_assert(sizeof(int8_t)==1 && sizeof(+(int8_t)0)==2);
 static_assert((int8_t)255==-1 && (char)255==255);
 static_assert((int8_t)128>>1==-64);
 static_assert((unsigned long)(int8_t)128==0xffffff80UL);
 enum { Negative=(int8_t)255 };
 static_assert(Negative==-1);
 int initialized=(int8_t)128;
 struct S { char signed shift; char value; };
 static_assert(sizeof(struct S)==2);
 struct S feature={-3,255};
 static const int8_t offsets[]={-128,-1,0,127};
 int8_t bytes[2]={-1,5};
 int combined, quotient, high, as_unsigned;
 unsigned long extended;
 unsigned char flags;
 int8_t adjust(int8_t x){return x+feature.shift;}
 unsigned char pack(bool a, _Bool b, bool c){return a+2*b+4*c;}
 void main(){
   int8_t local[2]={offsets[0],offsets[1]};
   combined=adjust(bytes[0])+local[0];
   bytes[1]=adjust(bytes[1]);
   quotient=bytes[1]/(int8_t)128;
   high=feature.shift>>1;
   extended=local[1];
   as_unsigned=(unsigned char)local[1];
   flags=pack(256,0,0x10000UL);
 }
 `
	m := newMachine(mustParseIR(t, src))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint64{"initialized": 0xff80, "combined": 0xff7c, "quotient": 0, "high": 0xfffe, "extended": 0xffffffff, "as_unsigned": 255, "flags": 5} {
		if got := m.mem[name]; got != want {
			t.Errorf("%s = %#x, want %#x", name, got, want)
		}
	}
}

func TestByteDiagnostics(t *testing.T) {
	for _, src := range []string{
		"int f(bool);int f(char);",
		"int f(signed char);int f(unsigned char);",
		"int f(bool *p);int f(unsigned char *p);",
		"char bytes[(signed char)-1];",
		"char bytes[256]={[(signed char)-1]=1};",
		"[[djnz51::sfr((signed char)-128)]] volatile unsigned char port;",
	} {
		if _, err := Parse([]byte(src + " void main(){}")); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
