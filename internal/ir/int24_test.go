package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestInt24(t *testing.T) {
	const src = `#include <stdint.h>
 static_assert(sizeof(int24_t)==3 && sizeof(uint24_t)==3);
 static_assert(INT24_WIDTH==24 && UINT24_WIDTH==24);
 static_assert(INT24_MIN==-8388608L && INT24_MAX==8388607L);
 static_assert(UINT24_MAX==16777215UL);
 static_assert((int24_t)-1 < 65535U);
 static_assert(UINT24_MAX+1 == 0);
 static_assert(UINT24_MAX+1L == 16777216L);
 static_assert((long)(int24_t)0x800000UL == -8388608L);
 struct Buffer {uint8_t n; uint24_t total;};
 static_assert(sizeof(struct Buffer)==4);
 uint24_t a=UINT24_MAX;
 int24_t b=INT24_MIN;
 long result;
 void main(void){
   a+=2;
   result=b+(int24_t)a;
 }`
	path := filepath.Join(t.TempDir(), "types.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	pp, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(mustParseIR(t, string(pp)))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["a"] != 1 || int32(m.mem["result"]) != -8388607 {
		t.Fatal(m.mem)
	}
}

func TestInt24ConstantOverflow(t *testing.T) {
	for _, expr := range []string{"(__int24)8388607L+1", "(__int24)1<<23", "(__int24)-8388608L/-1", "(__int24)-8388608L%-1"} {
		if _, err := Parse([]byte("long n=" + expr + "; void main(){}")); err == nil || !strings.Contains(err.Error(), "overflow") {
			t.Errorf("%s: %v", expr, err)
		}
	}
}
