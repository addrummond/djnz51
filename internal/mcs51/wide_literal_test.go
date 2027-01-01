package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestWideLiteralExecution(t *testing.T) {
	const src = `
volatile unsigned char command,sample,response;
const unsigned *p=L"XΩ" + 1;
const unsigned long *q=U"\U0001f642";
unsigned read(const unsigned *s,unsigned i){return s[i];}
void main(void){
    for(;;){
        if(command==3)for(;;){}
        unsigned i=sample;
        unsigned long a[]={U"\xffffffff🙂"};
        struct S {unsigned w[3];} x={u"🙂"};
        switch(i){
        case 0: response=(*p==0x3a9 && p[1]==0); break;
        case 1: response=(q[0]==0x1f642UL && q[1]==0); break;
        case 2: response=(a[0]==0xffffffffUL && a[1]==0x1f642UL && !a[2]);break;
        case 3: response=(x.w[0]==0xd83d && x.w[1]==0xde42 && !x.w[2]);break;
        case 4: response=(read(u"PADΩ",i+126)==0x3a9);break;
        default: response=(U"abcde🙂"[i]==U'🙂');break;
        }
    }
}`
	body := strings.Replace(src, "PAD", strings.Repeat("a", 130), 1)
	for _, name := range []string{"efm8sb10f8g", "efm8lb12f64e"} {
		t.Run(name, func(t *testing.T) {
			dev, err := target.Parse(name)
			if err != nil {
				t.Fatal(err)
			}
			out, err := (buildCache{}).measure([]ir.Unit{{Name: "wide.c", Source: []byte(body)}}, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, body, out, []byte{0, 1, 2, 3, 4, 5, 6}, []byte{1, 1, 1, 1, 1, 1, 0})
		})
	}
}
