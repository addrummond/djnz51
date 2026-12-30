package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestStoredPointerPlacement(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char buf[3];
	unsigned char *next;
	void init(){ next=buf+1; }
	void main(){
		while(1){
			if(command==3){while(1){}}
			init();
			*next++=sample;
			*next=5;
			--next;
			response=*next+next[1];
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := compilePlaced(p, false, map[string]string{"buf": space})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.Listing, ".internal") || strings.Contains(out.Listing, " MOVC\n") || strings.Contains(out.Listing, "MOVXA@DPTR") != (space == "XDATA") {
			t.Fatal(out.Listing)
		}
		runStorage(t, src, out, []byte{0, 90, 251, 255}, []byte{5, 95, 0, 4})
	}
}

func TestStoredPointerFallback(t *testing.T) {
	const src = `
	unsigned char buf[3];
	unsigned char *unknown;
	unsigned char *next;
	volatile unsigned char input, response;
	void main(){
		next=buf;
		if(input){++unknown;next=unknown;}
		response=*next;
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"MOVA@R0", "MOVXA@DPTR", " MOVC\n"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatal(out.Listing)
		}
	}
}

func TestStoredPointerThreeRegions(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char small[2], large[2];
	static const unsigned char text[]={7,8,9};
	const unsigned char *p;
	void main(){
		while(1){
			if(command==3){while(1){}}
			small[1]=12;
			large[1]=42;
			p=small;
			if(sample==1)p=large;
			if(sample==2)p=text;
			response=p[1];
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"small": "DATA", "large": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255}, []byte{12, 42, 8, 12})
}
