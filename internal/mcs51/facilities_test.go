package mcs51

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestTargetFacilities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facilities.c")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`
#include <stdint.h>
#include <limits.h>
#include <stdarg.h>
#include <stdarg.h>
#include <djnz51.h>
#if (0xffffffffffffffffULL >> 63) != 1
#error preprocessor requires 64-bit arithmetic
#endif
#define CALL(fn, ...) fn(__VA_ARGS__)
static_assert(sizeof(long long)==8 && sizeof(uint64_t)==8);
static_assert(LLONG_MIN==INT64_MIN && LLONG_MAX==INT64_MAX);
static_assert(UINT64_C(18446744073709551615)==ULLONG_MAX);
static_assert(INT64_C(9223372036854775807)==INTMAX_MAX);
static_assert(UINT64_MAX == UINTMAX_MAX && LLONG_WIDTH==64);
uint32_t add(uint32_t a,uint32_t b){return a+b;}
volatile uint32_t result;
void main(void){result=CALL(add,UINT32_MAX,1UL);djnz51_nop();}
`)
	if _, err := CompileFiles([]string{path}, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ src, why string }{
		{"long long long n;", "width"},
		{"unsigned long long n=18446744073709551616ULL;", "literal"},
		{"int f(int,...); int f(int x){return x;}", "conflicting"},
		{"int f(int,...,int);", "expected"},
		{"typedef int (*Log)(int,...); int f(int a){return a;} Log g=f;", "callback"},
		{"void f(){va_list a;va_start(a);}", "variadic function"},
		{"void f(int x,int y,...){va_list a;va_start(a,x);}", "final named"},
		{"void f(int x,...){va_start(x,x);}", "va_list"},
		{"void f(int x,...){va_list a;va_start(a,x);int v=va_arg(a,char);}", "promoted"},
		{"void f(int x,...){va_list a;va_start(a,x);int v=va_arg(a,void);}", "promoted"},
		{"void pause(){djnz51_nop(3);}", "expected"},
	} {
		write("#include <djnz51.h>\n#include <stdarg.h>\n" + tc.src + "\nvoid main(void){}")
		if _, err := ParseFiles([]string{path}, nil, nil); err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%s: got %v, want %q", tc.src, err, tc.why)
		}
	}
}

// Compare the same request with a known base, a specialized helper and
// a runtime address. The size logs are measurements, not pass thresholds.
func TestByteTransferCosts(t *testing.T) {
	const harness = `
 typedef unsigned char Byte;
 volatile Byte command,sample,response;
 Byte dst[16];
 %s
 void main(){
    while(1){
        if(command==3){while(1){}}
        Byte x=sample;
        %s
        response=dst[x&15];
    }
 }`
	const source = "Byte src[16];"
	const copyCall = "src[x&15]=x; copy(dst,src,16);"
	const fillCall = "fill(dst,x,16);"
	for _, tc := range []struct{ name, decl, body string }{
		{"copy/indexed", source, "src[x&15]=x; for(Byte i=0;i<16;i++) dst[i]=src[i];"},
		{"copy/typed", source + "void copy(Byte *d,const Byte *s,unsigned n){while(n--) *d++=*s++;}", copyCall},
		{"copy/void", source + "void copy(void *dst,const void *src,unsigned n){Byte *d=dst;const Byte *s=src;while(n--) *d++=*s++;}", copyCall},
		{"fill/indexed", "", "for(Byte i=0;i<16;i++) dst[i]=x;"},
		{"fill/typed", "void fill(Byte *d,int v,unsigned n){while(n--) *d++=v;}", fillCall},
		{"fill/void", "void fill(void *dst,int v,unsigned n){Byte *d=dst;while(n--) *d++=v;}", fillCall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(harness, tc.decl, tc.body)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d bytes flash, %d RAM + %d stack", len(out.Image), out.Map.RAM, out.Map.Stack)
			var inputs []byte
			for i := range 32 {
				inputs = append(inputs, byte(i*23+1))
			}
			runStorage(t, src, out, inputs, inputs)
		})
	}
}

func TestVariadicSelectors(t *testing.T) {
	src := atomicSource(t, `
#include <stdarg.h>
typedef int (*Op)(int);
typedef int (*Log)(int,...);
static int plus(int n){return n+2;}
static int twice(int n){return n*2;}
static int apply(va_list ap){
 Op fn=va_arg(ap,Op);
 int arg=va_arg(ap,int);
 return fn(arg);
}
static int f(int n,...){
 va_list ap;va_start(ap,n);
 int r=apply(ap);va_end(ap);
 return r+n;
}
static int g(int n,...){
 va_list ap;va_start(ap,n);
 Op fn=va_arg(ap,Op);
 int r=fn(va_arg(ap,int));va_end(ap);
 return r-n;
}
volatile unsigned char command,sample,response;
void main(void){for(;;){
 if(command==3)for(;;){}
 Log log=sample?f:g;
 Op fn=sample==1?plus:twice;
 response=log(2,fn,7);
}}`)
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 255}, []byte{12, 11, 16})
}

func TestFreestandingLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.c")
	src := `#include <stdint.h>
#include <stddef.h>
#include <stdatomic.h>
#include <stdbool.h>
#if PTRDIFF_MAX < 65535 || PTRDIFF_MIN > -65535 || UINTPTR_MAX < 65535
#error invalid range
#endif
#ifdef __DJNZ51_FAR_POINTERS__
#if UINTPTR_MAX != 16777215UL || INTPTR_MAX != 8388607L
#error invalid far limits
#endif
#endif
_Static_assert(sizeof(true)==sizeof(int) && sizeof(false)==sizeof(int),"boolean constants");
_Static_assert(sizeof(ptrdiff_t)==3 && sizeof(atomic_ptrdiff_t)==3,"difference width");
_Static_assert(_Generic(PTRDIFF_MIN,ptrdiff_t:1,default:0),"difference type");
_Static_assert(_Generic(UINTPTR_MAX,uintptr_t:1,default:0),"pointer type");
_Static_assert(sizeof(__DATE__)==12 && sizeof(__TIME__)==9,"translation time");
int data[5];
_Static_assert(_Generic(&data[3]-data,ptrdiff_t:1,default:0),"subtraction type");
volatile ptrdiff_t diff;
void main(void){diff=&data[1]-&data[4];}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"efm8sb10f8g", "efm8lb12f64e"} {
		dev, _ := target.Parse(name)
		out, err := CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
		m.start()
		m.until("@halt")
		if got := m.read("diff"); got != 0xfffffd {
			t.Fatalf("%s: %x", name, got)
		}
	}
}

// A CODE array on a 64K target can exceed the range of a signed int.
func TestWidePointerDifference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide.c")
	src := `#include <stddef.h>
static const unsigned char table[40000]={[39999]=1};
volatile unsigned offset=40000U;
volatile ptrdiff_t forward, reverse;
void main(void){
 const unsigned char *p=table+offset;
 forward=p-table;
 reverse=table-p;
}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8lb12f64e")
	out, err := CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev})
	if err != nil {
		t.Fatal(err)
	}
	m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
	m.start()
	m.until("@halt")
	if a, b := m.read("forward"), m.read("reverse"); a != 40000 || b != 1<<24-40000 {
		t.Fatalf("differences %x %x", a, b)
	}
}

func TestC11FreestandingHeaders(t *testing.T) {
	for _, name := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
		t.Run(name, func(t *testing.T) {
			dev, err := target.Parse(name)
			if err != nil {
				t.Fatal(err)
			}
			out, err := CompileFilesWithOptions([]string{"testdata/freestanding.c"}, nil, nil, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
			m.start()
			m.until("@halt")
			if got := m.read("output"); got != 42 {
				t.Fatalf("got %d, want 42", got)
			}
		})
	}
}

func TestC11IndependentHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "header.c")
	for _, header := range []string{"float", "iso646", "limits", "stdalign", "stdarg", "stdbool", "stddef", "stdint", "stdnoreturn"} {
		t.Run(header, func(t *testing.T) {
			include := "#include <" + header + ".h>\n"
			if err := os.WriteFile(path, []byte(include+include+"void main(void){}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := CompileFilesWithOptions([]string{path}, nil, nil, Options{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStandardLibraryLinkage(t *testing.T) {
	const headers = `extern int (abs)(int);
float fabsf(float);
#include <stdlib.h>
#include <string.h>
#include <math.h>
#include <stdio.h>
#include <fenv.h>
#include <stdbit.h>
extern size_t (strlen)(const char *);
int puts(const char *);
extern int fegetround(void);
extern unsigned stdc_bit_width_ui(unsigned);
`
	const check = `int check(int (*a)(int), size_t (*s)(const char *), float (*f)(float),
          int (*p)(const char *), int (*r)(void), unsigned (*bits)(unsigned))`
	dir := t.TempDir()
	var files []string
	for i, body := range []string{
		check + ` {
    return a == abs && s == strlen && f == fabsf && p == puts &&
           r == fegetround && bits == stdc_bit_width_ui;
}`,
		check + `;
[[djnz51::putchar]] static int emit(int c) { return c; }
volatile int result;
void main(void) { result = check(abs, strlen, fabsf, puts, fegetround, stdc_bit_width_ui); }`,
	} {
		path := filepath.Join(dir, fmt.Sprintf("unit%d.c", i))
		if err := os.WriteFile(path, []byte(headers+body), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	out, err := CompileFilesWithOptions(files, nil, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
	m.start()
	m.until("@halt")
	if m.read("result") != 1 {
		t.Fatal("standard library function addresses differ between translation units")
	}
}

func TestLibraryRedeclarations(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.c"), filepath.Join(dir, "b.c")
	build := func(decls string) (Output, error) {
		t.Helper()
		const headers = "#include <stdlib.h>\n#include <stdio.h>\n"
		for path, src := range map[string]string{
			a: `int magnitude(int n){return abs(n);}`,
			b: `int magnitude(int);
 volatile int input, result;
 [[djnz51::putchar]] static int emit(int c){return c;}
 void main(void){result=printf("v=%d",magnitude(input));}`,
		} {
			if err := os.WriteFile(path, []byte(headers+decls+src), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return CompileFiles([]string{a, b}, nil, nil, false)
	}
	base, err := build("")
	if err != nil {
		t.Fatal(err)
	}
	out, err := build("extern int (abs)(int);\nextern int printf(const char *, ...);\n")
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(out.Image, base.Image) {
		t.Fatalf("redeclarations changed the image (%d vs %d bytes)", len(out.Image), len(base.Image))
	}
	if _, err := build("extern long abs(int);\n"); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("incompatible prototype: %v", err)
	}
}

func TestProjectHeaderRedeclarations(t *testing.T) {
	dir := t.TempDir()
	put := func(name, src string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// A project header can shadow a bundled one. The C linkage rules
	// still make the body external in both files.
	put("stdlib.h", "inline int helper(void){return 1;}\n")
	const src = "#include <stdlib.h>\nextern int helper(void);\n"
	files := []string{put("a.c", src+"void main(void){helper();}"), put("b.c", src)}
	if _, err := CompileFiles(files, []string{dir}, nil, false); err == nil || !strings.Contains(err.Error(), `duplicate definition of "helper"`) {
		t.Fatalf("project header linkage: %v", err)
	}
}
