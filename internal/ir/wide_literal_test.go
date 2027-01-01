package ir

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestWideLiteralTypes(t *testing.T) {
	src, err := cpp.ProcessSource("wide.c", []byte(`
#include <stdint.h>
#include <stddef.h>
#include <uchar.h>
_Pragma(L"STDC FP_CONTRACT OFF")
#if __STDC_UTF_16__ != 1 || __STDC_UTF_32__ != 1
#error wrong UTF encoding
#endif
#define JOIN(a,b) a##b
#if L'\xffff' != 65535 || U'\U0001f642' != 0x1f642 || u'京' != 0x4eac || JOIN(U,'A') != 65
#error bad wide character constant
#endif
_Static_assert(_Generic(L'a',wchar_t:1,default:0),"wchar_t");
_Static_assert(_Generic(u'a',char16_t:1,default:0),"char16");
_Static_assert(_Generic(U'a',char32_t:1,default:0),"char32");
_Static_assert(_Generic(u"abc",uint16_t*:1,default:0),"decay");
_Static_assert(_Generic(&U"abc",uint32_t(*)[4]:1,default:0),"whole array");
_Static_assert(sizeof(L"α" "b")==6 && sizeof("a" u"🙂")==8,"UTF-16");
_Static_assert(sizeof(U"🙂")==8 && sizeof(u8"🙂")==5,"UTF-32 and UTF-8");
_Static_assert(u'\777'==511 && L'\xffff'==65535u && U'\xffffffff'==UINT32_MAX,"escapes");
_Static_assert(L'ab'=='b' && u'🙂'==0xde42, "last code unit");
wchar_t full[2] = L"\u03a9" "A";
char32_t padded[3] = {U"\xffffffff"};
wchar_t words[][3]={L"Α",u"\xd800" "z"};
char32_t points[]={U"\U0001F642\x00\xffffffff"};
void main(void){}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := mustParseIR(t, string(src))
	for name, want := range map[string]string{
		"full":   "\xa9\x03A\x00",
		"padded": "\xff\xff\xff\xff\x00\x00\x00\x00\x00\x00\x00\x00",
		"words":  "\x91\x03\x00\x00\x00\x00\x00\xd8z\x00\x00\x00",
		"points": "\x42\xf6\x01\x00\x00\x00\x00\x00\xff\xff\xff\xff\x00\x00\x00\x00",
	} {
		if got := string(p.Initial[name]); got != want {
			t.Errorf("%s = % x, want % x", name, got, want)
		}
	}
}

func TestWideLiteralDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`_Static_assert(0,L"\x3a9");`, "Ω"},
		{`_Static_assert(1,U"ok" u8"bad");`, "incompatible string"},
		{`unsigned a[]=u8"a" L"x";`, "incompatible string"},
		{`unsigned a[]=L"a" u"x";`, "incompatible string"},
		{`char a[]=U"x";`, "incompatible string"},
		{`unsigned a[]="x";`, "incompatible string"},
		{`unsigned long a[]=L"x";`, "incompatible string"},
		{`unsigned a[1]=u"🙂";`, "string too long"},
		{`unsigned a[]=u"\x10000";`, "invalid escape"},
		{`unsigned a[]=L"\ud800";`, "invalid escape"},
		{`unsigned a=L'\x10000';`, "invalid character"},
		{`unsigned long a=U'\x100000000';`, "invalid character"},
		{`unsigned a=u'';`, "invalid character"},
		{`unsigned char *a=L"x";`, "incompatible pointer"},
	} {
		if _, err := Parse([]byte(tc.src + "void main(void){}")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %s", tc.src, err, tc.want)
		}
	}
}
