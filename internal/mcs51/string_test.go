package mcs51

import (
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestStringHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "strings.c")
	src := `#include <string.h>
#include <string.h>
volatile unsigned char command,sample,response;
char buffer[] = "abc";
const char label[] = "Test\0ignored";
void main(void) {
    for (;;) {
        if (command == 3) for (;;) {}
        buffer[1] = sample;
        response = strlen(buffer) + strlen(label);
    }
}`
	data, err := cpp.ProcessOverlay(path, nil, nil, map[string][]byte{path: []byte(src)})
	if err != nil {
		t.Fatal(err)
	}
	out, err := Compile(data, false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, string(data), out, []byte{0, 1, 0}, []byte{5, 7, 5})
}

func TestFreestandingLibrary(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       uint64
	}{
		{"copy", `char a[9]; memset(a, 'z', sizeof a); strcpy(a,"ab"); strcat(a,"cd"); strncat(a,"efg",2); strncpy(a+6,"!",3); result=strcmp(a,"abcdef!")==0 && !a[8];`, 1},
		{"move", `char b[8]; memcpy(b,"abcde",6); memmove(b+1,b,5); memmove(b,b+2,4); result=memcmp(b,"bcde",4)==0 && memchr(b,'d',3)==b+2;`, 1},
		{"search", `char a[]="123abc1"; result=strchr(a,'1')==a && strrchr(a,'1')==a+6 && strchr(a,0)==a+7 && !strchr(a,'x') && strstr(a,"3ab")==a+2 && strpbrk(a,"cb")==a+4 && strspn(a,"123")==3 && strcspn(a,"abc")==3;`, 1},
		{"bounds", `char s[]="ab"; result=memcmp("a","b",0)==0 && memcmp("\xff","a",1)>0 && !memchr(s,'a',0) && strncmp("axb","ay",1)==0 && strstr(s,"")==s && !strstr(s,"abc");`, 1},
		{"convert", `result=atoi(" -32768x")==(-32767-1) && atol("\t+123456")==123456L && atoll("-9876543210")==-9876543210LL;`, 1},
		{"abs", `result=abs(-12)+labs(-23L)+llabs(-34LL);`, 69},
		{"div", `div_t x=div(-19,5); ldiv_t y=ldiv(34,-7); lldiv_t z=lldiv(-49LL,8LL); result=x.quot==-3 && x.rem==-4 && y.quot==-4 && y.rem==6 && z.quot==-6 && z.rem==-1;`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "lib.c")
			src := "#include <stdlib.h>\n#include <string.h>\nvolatile unsigned result; void main(void){" + tc.body + "}"
			data, err := cpp.ProcessOverlay(path, nil, nil, map[string][]byte{path: []byte(src)})
			if err != nil {
				t.Fatal(err)
			}
			m := buildTestImage(t, string(data))
			m.start()
			m.until("@halt")
			if got := m.read("result"); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
