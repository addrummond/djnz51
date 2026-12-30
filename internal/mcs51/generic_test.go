package mcs51

import (
	"github.com/addrummond/djnz51/internal/cpp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenericDispatch(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 volatile unsigned char calls;
 unsigned char inc(unsigned char x){calls++; return x+1;}
 unsigned char unused(unsigned char x){calls+=10;return x+2;}
 unsigned char dispatch(unsigned char v){
   return _Generic(v, unsigned char:inc,default:unused)(v);
 }
 void main(void){for(;;){
   if(command==3) for(;;){}
   unsigned char x=sample;
   calls=0;
   _Generic(x, unsigned char:x,default:calls) += 2;
   unsigned char r=_Generic(x++, unsigned char:dispatch(x),default:unused(x));
   response=r+calls;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, "unused") {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 33, 254}, []byte{4, 37, 2})
}

func TestGenericMacro(t *testing.T) {
	const src = `#include <stdint.h>
uint8_t adjust8(uint8_t x) { return x + 1; }
uint16_t adjust16(uint16_t x) { return x + 2; }
#define adjust(x) _Generic((x), uint8_t: adjust8, uint16_t: adjust16)(x)
volatile unsigned char command,sample,response;
void main(void){
 for(;;){
  if(command==3)for(;;){}
  uint8_t i=sample;
  uint16_t j=sample;
  uint8_t a[(sample&7)+1];
  a[sizeof a-1]=adjust(i++);
  response=a[sizeof a-1]+adjust(j++)+i+j;
 }
}`
	path := filepath.Join(t.TempDir(), "generic.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := CompileFiles([]string{path}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	expanded, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, string(expanded), out, []byte{0, 1, 7, 255}, []byte{5, 9, 33, 1})
}
