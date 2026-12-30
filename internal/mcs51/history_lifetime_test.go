package mcs51

import "testing"

func TestHistoricalCompoundLiteralLifetime(t *testing.T) {
	t.Run("re-evaluate-same-literal-through-goto", func(t *testing.T) {
		historicalPair(t, `struct Pair { unsigned char a,b; };`, `
 struct Pair *first=0,*p=0;
 unsigned char i=0;
 unsigned sum=0;
again:
 p=&(struct Pair){(unsigned char)(x+i),(unsigned char)(y-i)};
 if(i==0)first=p;
 sum+=p->a+3u*p->b;
 ++i;
 if(i<4)goto again;
 result=((unsigned long)(first==p && first->a==p->a)<<24)|((unsigned long)sum<<8)|p->b;`, func(x, y byte) uint32 {
			var sum uint32
			for i := byte(0); i < 4; i++ {
				a, b := x+i, y-i
				sum += uint32(a) + 3*uint32(b)
			}
			return 1<<24 | sum<<8 | uint32(y-3)
		})
	})

	t.Run("nested-aggregate-compound-copy", func(t *testing.T) {
		historicalPair(t, `
 struct Inner { unsigned char value, omitted; };
 struct Outer { struct Inner items[2]; unsigned char tail; };
 struct Outer transform(struct Outer in){
   in.items[0].value+=in.items[1].value;
   in.tail+=in.items[0].omitted;
   return in;
 }`, `
 struct Outer original=(struct Outer){.items={{.value=x},{.value=y}},.tail=7};
 struct Outer copy=transform(original);
 original.items[0].value++;
 result=((unsigned long)copy.items[0].value<<24)|
        ((unsigned long)copy.items[0].omitted<<16)|
        ((unsigned)copy.items[1].value<<8)|copy.tail;`, func(x, y byte) uint32 {
			return uint32(x+y)<<24 | uint32(y)<<8 | 7
		})
	})
}

func TestHistoricalUnionAddressOverride(t *testing.T) {
	for name, src := range map[string]string{
		"word":    "union U {unsigned char *ptr;unsigned word;}; union U u={.ptr=&cell,.word=0x2345};",
		"partial": "struct S {unsigned char a; unsigned char *p;}; union U {struct S s;unsigned word;}; union U u={.s.p=&cell,.word=0x2345};",
		"nested":  "struct S{ unsigned char *p; }; union U {struct S s;unsigned word;}; union U u={.s.p=&cell,.word=0x2345};",
	} {
		t.Run(name, func(t *testing.T) {
			m := buildTestImage(t, "unsigned char cell;volatile unsigned result;"+src+"void main(void){result=u.word;}")
			m.start()
			m.until("@halt")
			if got := m.read("result"); got != 0x2345 {
				t.Fatalf("got %#x want 0x2345\n%s", got, m.out.Listing)
			}
		})
	}
}

func TestHistoricalAdjacentAddresses(t *testing.T) {
	m := buildTestImage(t, `
 unsigned char x=15,y=29;
 union U {unsigned char *p;unsigned word;};
 struct S {unsigned char *first; union U u; unsigned char *last;};
 struct S s={.first=&x,.u.p=&x,.last=&y,.u.word=0x2345};
 struct S t={.first=&x,.u.word=1,.last=&y,.u.p=&x,.u.p=&y};
 volatile unsigned long result;
 volatile unsigned char value;
 void main(void){
 result=((unsigned long)*s.first<<24)|((unsigned long)*s.last<<16)|s.u.word;
 value=*t.u.p;
 }`)
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 0x0f1d2345 || m.read("value") != 29 {
		t.Fatalf("got %#x %d", got, m.read("value"))
	}
}
