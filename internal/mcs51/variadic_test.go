package mcs51

import (
	"github.com/addrummond/djnz51/internal/cpp"
	"os"
	"path/filepath"
	"testing"
)

func TestVariadic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "variadic.c")
	if err := os.WriteFile(path, []byte(`
#include <stdarg.h>
#include <stdint.h>
volatile uint8_t command,sample,response;
int sum(unsigned n,...){
 va_list ap,copy;
 va_start(ap,n);
 va_copy(copy,ap);
 int result=0;
 if(n)result=va_arg(copy,int);
 while(n--)result+=va_arg(ap,int);
 va_end(ap);va_end(copy);
 return result;
}
unsigned fetch(va_list it){
 unsigned long v=va_arg(it,unsigned long);
 const char *text=va_arg(it,const char *);
 return (v>>24)+text[1];
}
unsigned pick(...){
 va_list ap;
 va_start(ap);
 unsigned r=fetch(ap);
 va_end(ap);
 return r;
}
void main(){
 while(1){
 if(command==3){while(1){}}
 uint8_t x=sample;
 int s=sum(3,x,(signed char)x,sum(2,4,7));
 response=s+sum(0)+pick((unsigned long)x<<24,"OK");
 }
 }`), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Compile(src, false)
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{1, 2, 3, 127, 128, 129, 254, 255}
	var want []byte
	for _, x := range inputs {
		want = append(want, x*4+15+'K')
	}
	runStorage(t, string(src), out, inputs, want)
}

func TestMixedVariadicWidths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mixed.c")
	if err := os.WriteFile(path, []byte(`
#include <stdint.h>
#include <stdarg.h>
typedef struct {unsigned char code; unsigned count;} Item;
volatile unsigned char command,sample,response;
uint64_t total;
unsigned char lane;
uint64_t wide(va_list *cursor){return va_arg(*cursor,uint64_t);}
uint64_t combine(unsigned char tag,...){
 va_list ap;
 va_start(ap);
 int a=va_arg(ap,int);
 uint24_t b=va_arg(ap,uint24_t);
 uint64_t v=wide(&ap);
 Item it=va_arg(ap,Item);
 unsigned *ptr=va_arg(ap,unsigned *);
 va_end(ap);
 return v+b+a+it.code+it.count+*ptr+tag;
}
void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 if(!lane){
 Item i={x,1337};
 unsigned u=x+100;
 total=combine(x,(signed char)x,(uint24_t)0xabcdeUL,
   ((uint64_t)x<<56)|0x123456789abcdefULL,i,&u);
 }
 response=total>>(lane*8);
 if(++lane==8)lane=0;
 }
 }`), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Compile(src, false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want []byte
	for _, x := range []byte{0, 1, 127, 128, 254, 255} {
		v := uint64(x)<<56 | 0x123456789abcdef
		v += uint64(0xabcde + int(int8(x)) + 3*int(x) + 1437)
		for i := range 8 {
			in = append(in, x)
			want = append(want, byte(v>>(8*i)))
		}
	}
	runStorage(t, string(src), out, in, want)
}
