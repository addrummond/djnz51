package mcs51

import "testing"

func TestLogicalValues(t *testing.T) {
	const src = `
volatile unsigned char command,sample,response;
volatile unsigned char calls;
int hit(int x){ ++calls; return x; }
int identity(int x){ return x; }
int check(unsigned char x){return x && hit(x & 1) || hit(x & 2);}
void main(void){
	while(1){
		if(command==3){while(1){}}
		unsigned char x=sample;
		calls=0;
		int a=check(x);
		int b;
		b=identity((x && hit(x)) || 0);
		int c=4 + (x || hit(0));
		x && hit(7);
		response=a + 2*b + 4*c + 32*calls;
	}
}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	// For zero only the false OR operands run. Odd inputs skip the
	// second call in check. Even nonzero inputs run both calls.
	runStorage(t, src, out, []byte{0, 1, 2, 3, 4, 255}, []byte{80, 119, 151, 119, 150, 119})
}

func TestFunctionNameAndStringSize(t *testing.T) {
	const src = `
volatile unsigned char command,sample,response;
_Static_assert(sizeof "" == 1, "empty");
_Static_assert(sizeof(("a\0" "\101" "\xff")) == 5, "concatenated");
_Static_assert(sizeof "abc"[1] == 1, "element");
unsigned char at(const char *s, unsigned char n){return s[n];}
static unsigned char probe(unsigned char i){
	_Static_assert(sizeof __func__ == 6, "function name");
	return at(__func__, i) + __func__[0] + sizeof("a" "bc");
}
void main(){
	while(1){
		if(command==3){while(1){}}
		response=probe(sample);
	}
}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 3, 4, 5}, []byte{228, 230, 227, 214, 217, 116})
}
