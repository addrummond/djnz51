package mcs51

import (
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/place"
)

func TestBoundedFormatting(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
#include <stdio.h>
char s[48], t[6];
int a,b,c;
void main(void){
 a=sprintf(s,"%05d|%-4.2s|%04X|%.0d|%3c|%08.2f",-42,"abcd",31U,0,'!',-1.125);
 t[5]='!';
 b=snprintf(t,5,"x%.3f",1.25);
 c=snprintf(NULL,0,"%6u",3U);
}`)
	m.start()
	m.until("@halt")
	const want = "-0042|ab  |001F||  !|-0001.12"
	if got := string(m.slot("s")[:len(want)+1]); got != want+"\x00" || m.read("a") != uint64(len(want)) {
		t.Fatalf("sprintf %q (%d)", got, m.read("a"))
	}
	if got := string(m.slot("t")); got != "x1.2\x00!" || m.read("b") != 6 || m.read("c") != 6 {
		t.Fatalf("snprintf %q (%d, %d)", got, m.read("b"), m.read("c"))
	}
}

func TestFixedDecimalLiteral(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
#include <stdio.h>
char s[32]; unsigned n; volatile double value;
[[djnz51::putchar]] int emit(int c){s[n++]=c;return c;}
void main(void){printf("x=%1.2f %.0f %f",value,3.5,0.25f);}`)
	m.start()
	m.write("value", refFloat(-1.125, doubleShift))
	m.until("@halt")
	if got := string(m.slot("s")[:m.read("n")]); got != "x=-1.12 4 0.250000" {
		t.Fatalf("printf %q", got)
	}
	if m.out.Map.FunctionBytes["private1.__fixed_real"] == 0 || m.out.Map.FunctionBytes["private1.__print_real"] != 0 {
		t.Fatal(m.out.Map.FunctionBytes)
	}
}

func TestDoubleSquareRoot(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
#include <tgmath.h>
volatile double x,y;
void main(void){y=sqrt(x);}`)
	for _, bits := range []uint64{0, 1, 0x800000000000, 0x7fffffffff, 0x7f7fffffffff, 0x7f8000000000, 0x7f8000000001, refFloat(2, doubleShift), refFloat(-1, doubleShift), refFloat(1+0x1p-30, doubleShift)} {
		m.start()
		m.write("x", bits)
		m.until("@halt")
		want := math.Sqrt(decodeFloat(bits, doubleShift))
		got := m.read("y")
		if math.IsNaN(want) {
			if !math.IsNaN(decodeFloat(got, doubleShift)) {
				t.Fatalf("sqrt(%x)=%x", bits, got)
			}
			continue
		}
		// Rounding to binary64 first can put a result exactly on a tie.
		root := new(big.Float).SetPrec(128).Sqrt(big.NewFloat(decodeFloat(bits, doubleShift)))
		if expected := refDouble(root); got != expected {
			t.Fatalf("sqrt(%x)=%x want %x", bits, got, expected)
		}
	}
}

func TestXDataConstraints(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
[[djnz51::xdata_at(0)]] unsigned char reserved;
[[djnz51::xdata_at(0x102)]] alignas(2) unsigned char fixed[3]={4,5,6};
[[djnz51::xdata]] alignas(16) unsigned char buf[7];
unsigned char *p=fixed+1;
volatile unsigned char result;
void main(void){buf[0]=*p; result=buf[0]+reserved;}`)
	m.start()
	m.until("@halt")
	l := m.out.Map.Locations
	if l["reserved"] != (place.Location{Space: place.XDATA}) || l["fixed"].Address != 0x102 || l["buf"].Address == 0 || l["buf"].Address%16 != 0 || m.read("result") != 5 {
		t.Fatal(l, m.read("result"))
	}
	for _, tc := range []struct{ src, msg string }{
		{"[[djnz51::xdata_at(2)]] char a[3]; [[djnz51::xdata_at(4)]] char b;", "overlap"},
		{"[[djnz51::xdata_at(65535)]] char a[3];", "exceeds"},
		{"[[djnz51::xdata_at(1)]] alignas(2) char a;", "alignment"},
		{"[[djnz51::xdata_at(0)]] extern char a; [[djnz51::xdata_at(2)]] char a;", "conflicting"},
	} {
		if _, err := Compile([]byte(tc.src+" void main(void){}"), false); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestPortWarnings(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
volatile unsigned n;
unsigned char *p;
void main(void){
 n=(unsigned)p;
 p=(unsigned char *)n;
 p=(unsigned char *)0;
 while(1) {}
 while(1) {
    // Intentional idle loop.
 }
 while(n) {
#ifdef OTHER_COMPILER
  n++;
#endif
 }
 for(;;){
#ifdef OTHER_COMPILER
  n++;
#endif
 }
}`)
	if w := m.out.Warnings; len(w) != 3 {
		t.Fatalf("warnings %v", w)
	}
}

func TestIntegerFormatLiterals(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
#include <stdio.h>
char a[48], b[32]; unsigned used; int n;
[[djnz51::putchar]] int emit(int c){a[used++]=c;return c;}
void main(void){
 printf("%04X %x %06x %X ",31U,0U,43981U,65535U);
 printf("%d/%u",-32767-1,65535U);
 n=sprintf(b,"%i and %u",-32767-1,65535U);
}`)
	m.start()
	m.until("@halt")
	if got := string(m.slot("a")[:m.read("used")]); got != "001F 0 00abcd FFFF -32768/65535" {
		t.Fatal(got)
	}
	if got := string(m.slot("b")[:m.read("n")+1]); got != "-32768 and 65535\x00" {
		t.Fatal(got)
	}
	if m.out.Map.FunctionBytes["vprintf"] != 0 || m.out.Map.FunctionBytes["private1.__buffer_format"] != 0 {
		t.Fatal(m.out.Map.FunctionBytes)
	}
}

func TestSharedRandStream(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for i, src := range []string{`
#include <stdlib.h>
int next(void);
volatile int a,b,c;
void main(void){a=rand();b=next();srand(1);c=next();}`, `
#include <stdlib.h>
int next(void){return rand();}`} {
		path := filepath.Join(dir, []string{"a.c", "b.c"}[i])
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	out, err := CompileFiles(paths, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	m := &imageMachine{t: t, out: out}
	for addr, v := range out.Image {
		m.cpu.Code[addr] = v
	}
	m.start()
	m.until("@halt")
	if m.read("a") != 16838 || m.read("b") != 5758 || m.read("c") != 16838 {
		t.Fatal(m.read("a"), m.read("b"), m.read("c"))
	}
}

func TestUnusedRandStorage(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", `
#include <stdlib.h>
volatile int n;
void main(void){n=abs(n);}`)
	if _, ok := m.out.Map.Locations["__djnz_rand_state"]; ok {
		t.Fatal("unused generator occupies RAM")
	}
}

func TestInferredPointerTable(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
const unsigned char a[]={17,31}, b[]={53,71};
const unsigned char *slots[]={a+1,b};
volatile unsigned char i,result;
void main(void){result=*slots[i];}`)
	if _, ok := m.out.Map.Locations["slots"]; ok {
		t.Fatal("read-only table still occupies RAM")
	}
	for i, want := range []uint64{31, 53} {
		m.start()
		m.write("i", uint64(i))
		m.until("@halt")
		if got := m.read("result"); got != want {
			t.Fatalf("slots[%d] points to %d, want %d", i, got, want)
		}
	}
}
