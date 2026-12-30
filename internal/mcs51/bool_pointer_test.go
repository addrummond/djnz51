package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestBoolPointer(t *testing.T) {
	const src = `
 bool flag = true, other, packed;
 volatile unsigned char command, sample, response;
 void set(_Bool *p, int v) { *p=v; }
 bool get(const bool *p) { return p[0]; }
 bool param(bool b) { bool *p=&b; *p=!b; return b; }
 void main(){
   for (;;) {
     if(command==3){for(;;){}}
     unsigned char v=sample;
     void *address=&flag;
     bool *ptr=address;
     bool local=false;
     set(&other, v & 2);
     set(&local, v & 4);
     packed=v & 8;
     if(v!=255) *ptr=(unsigned int)(v & 1)<<8;
     response=flag+2*get(&other)+4*local+8*packed+16*param(flag);
   }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"", "DATA", "IDATA", "XDATA"} {
		fixed := map[string]string{"packed": "BIT"}
		if space != "" {
			fixed["flag"] = space
		}
		out, err := compilePlaced(p, false, fixed)
		if err != nil {
			t.Fatal(err)
		}
		loc := out.Map.Locations
		if loc["flag"].Space == place.BIT || loc["other"].Space == place.BIT || loc["packed"].Space != place.BIT {
			t.Fatal(loc)
		}
		runStorage(t, src, out, []byte{255, 0, 1, 2, 4, 8, 15}, []byte{15, 16, 1, 18, 20, 24, 15})
	}
}
