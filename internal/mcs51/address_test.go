package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestStoredBytePointers(t *testing.T) {
	const src = `
 volatile unsigned char command; volatile unsigned char sample; volatile unsigned char response;
 unsigned char buf[3];
 static const unsigned char text[]={7,8,9};
 unsigned char *write;
 typedef struct {const unsigned char *str;} Feature;
 Feature f[1];
 unsigned char get(void) {
 const unsigned char *saved=f[0].str;
 unsigned char n=*(f[0].str);
 ++f[0].str;
 n+=f[0].str[0];
 f[0].str=saved;
 return n;
 }
 void main(){while(true){
 if(command==3){while(true){}}
 write=buf;
 *write++=sample;
 *write=5;
 f[0].str=buf;
 if(sample==0)f[0].str=text+1;
 response=get();
 }}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := compilePlaced(p, false, map[string]string{"buf": space})
		if err != nil {
			t.Fatal(err)
		}
		runStorage(t, src, out, []byte{1, 0, 255}, []byte{6, 17, 4})
	}
}
