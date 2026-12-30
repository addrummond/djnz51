package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestCompactPointerPages(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned char a[8], b[8];
 unsigned char *cursor;
 void reset(unsigned char n) {
   cursor=a;
   if(n&1)cursor=b;
 }
 void main(){
  for(;;){
   if(command==3){for(;;){}}
   unsigned char n=sample;
   reset(n);
   *cursor++=n;
   *cursor=17;
   response=cursor[-1]+*cursor+sizeof(cursor);
  }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a, b    string
		compact bool
	}{
		{"DATA", "IDATA", true}, {"XDATA", "XDATA", true}, {"DATA", "XDATA", false},
	} {
		t.Run(tc.a+"_"+tc.b, func(t *testing.T) {
			out, err := compilePlaced(p, false, map[string]string{"a": tc.a, "b": tc.b})
			if err != nil {
				t.Fatal(err)
			}
			if got := out.Map.PointerBytes["cursor"]; (got == 1) != tc.compact {
				t.Fatalf("pointer widths %v", out.Map.PointerBytes)
			}
			runStorage(t, src, out, []byte{0, 1, 2, 13, 254, 255}, []byte{19, 20, 21, 32, 17, 18})
		})
	}
}

func TestCompactFixedAndCode(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 static const unsigned char text[]={5,7,9,11};
 unsigned char value;
 unsigned char *fixed;
 const unsigned char *cursor;
 void main(){
  for(;;){
   if(command==3){for(;;){}}
   fixed=&value;
   *fixed=sample;
   cursor=text+(*fixed & 1);
   unsigned char first=*cursor++;
   response=first+*cursor+*fixed;
  }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := out.Map.PointerBytes["fixed"]; !ok || n != 0 || out.Map.PointerBytes["cursor"] != 1 {
		t.Fatal(out.Map.PointerBytes)
	}
	if _, ok := out.Map.Locations["fixed"]; ok {
		t.Fatal("fixed pointer still allocated")
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255}, []byte{12, 17, 14, 15})
}

func TestCompactPointerBarriers(t *testing.T) {
	for _, body := range []string{
		"if(p)result=*p;",
		"result=p==a;",
		"result=read(p);",
		"if(result)p=0; result=*p;",
		"unsigned char **pp=&p; result=**pp;",
		"q=p; result=*q;",
	} {
		src := `unsigned char a[4]; unsigned char *p, *q; volatile unsigned char result;
   unsigned char read(unsigned char *x){return *x;}
   void main(){p=a;` + body + "}"
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if _, compact := out.Map.PointerBytes["p"]; compact {
			t.Errorf("%s: %v", body, out.Map.PointerBytes)
		}
	}
}

func TestCompactSharedPointer(t *testing.T) {
	// Every access to the shared cursor remains volatile after narrowing.
	p, err := ir.Parse([]byte(`
 unsigned char buf[8];
 unsigned char *cursor;
 volatile unsigned char port;
 [[djnz51::interrupt(1)]] void tick(void) {port=*cursor++;}
 void main(void){cursor=buf;for(;;){}}
 `))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.PointerBytes["cursor"] != 1 {
		t.Fatal(out.Map.PointerBytes)
	}
	q, _ := compactStorage(p, compactSlots(p, out.Map, nil))
	for _, g := range q.Globals {
		if g.Name == "cursor" {
			if !g.Volatile || g.Type != ir.Byte {
				t.Fatal(g)
			}
			return
		}
	}
	t.Fatal("shared cursor removed")
}

func TestCompactLocalPointer(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned int words[5];
 void main(){
  for(;;){
   if(command==3){for(;;){}}
   unsigned char n=sample;
   unsigned int *p=words+(n&3);
   *p++=n+256;
   *p=9;
   response=(p[-1]>>8)+*p+p[-1];
  }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := compilePlaced(p, false, map[string]string{"words": space})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Map.PointerBytes) != 1 {
			t.Fatalf("%s: %v", space, out.Map.PointerBytes)
		}
		runStorage(t, src, out, []byte{0, 1, 2, 3, 254, 255}, []byte{10, 11, 12, 13, 8, 9})
	}
}
