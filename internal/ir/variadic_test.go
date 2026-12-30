package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestVariadicUnits(t *testing.T) {
	const header = `
 #include <stdarg.h>
 #include <stdint.h>
 typedef struct {uint64_t amount;int small;} Pair;
 Pair read_pair(const char *fmt,...);
 `
	dir := t.TempDir()
	var units []Unit
	for name, body := range map[string]string{
		"main.c": `
 uint64_t result;
 int small;
 void main(){
    Pair r=read_pair("A",0xfedcba9876543210ULL,(signed char)-3,3,(uint8_t)255);
    result=r.amount;
    small=r.small;
 }`,
		"read.c": `
 Pair read_pair(const char *fmt,...){
    va_list ap;
    va_start(ap,fmt);
    Pair r;
    r.amount=va_arg(ap,uint64_t);
    r.small=va_arg(ap,int);
    va_arg(ap,int);
    r.small+=va_arg(ap,int)+fmt[0];
    va_end(ap);
    return r;
 }`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(header+body), 0600); err != nil {
			t.Fatal(err)
		}
		src, err := cpp.Process(path, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, Unit{Name: name, Source: src})
	}
	prog, err := ParseUnits(units)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(prog)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 0xfedcba9876543210 || m.mem["small"] != 317 {
		t.Fatal(err, m.mem)
	}
}

func TestVariadicLimits(t *testing.T) {
	for _, tc := range []struct{ src, msg string }{
		{"int f(" + strings.Repeat("int,", 128) + "...);", "127 parameters"},
		{"int f(int,...);int f(int);", "conflicting"},
		{"void main(...){}", "main"},
		{"void f(int x,...){}void main(){f();}", "arguments"},
		{"void f(int x,...){}void main(){f(1" + strings.Repeat(",1ULL", 33) + ");}", "256 bytes"},
	} {
		if err := CheckUnit(Unit{Source: []byte(tc.src)}); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}
