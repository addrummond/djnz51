package mcs51

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestStdioOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.c")
	if err := os.WriteFile(path, []byte(`
#include <stdio.h>
volatile unsigned char command, sample, response;
unsigned char buf[64], used;
[[djnz51::putchar]] static int write_byte(int c) {
    if (used == sizeof buf || c == '!') return EOF;
    buf[used++] = c;
    return c;
}
void main(void) {
    while (1) {
        if (command == 3) while (1) {}
        unsigned char i = sample;
        if (i == 0) {
            int count = printf("%s%c%% %d %u %ld %lu", "A", 'Z', -32767-1, 65535U,
                               -2147483647L-1, 4294967295UL);
            int extra = printf(" %x %X %o %i", 255U, 255U, 8U, 0);
            int ok = puts("OK");
            int err = printf("a!b");
            buf[60] = count;
            buf[61] = extra;
            buf[62] = ok >= 0 && err < 0 && printf("%q") < 0;
        }
        response = buf[i];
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
	const first = "AZ% -32768 65535 -2147483648 4294967295"
	const second = " ff FF 10 0"
	want := []byte(first + second + "OK\na")
	inputs := make([]byte, len(want))
	for i := range inputs {
		inputs[i] = byte(i)
	}
	runStorage(t, string(src), out, append(inputs, 60, 61, 62), append(want, byte(len(first)), byte(len(second)), 1))
}

func TestPrintfIntegerRuntimeFormat(t *testing.T) {
	m := deviceMachine(t, "efm8lb11f16e", `
#include <stdio.h>
char format[8], output[8];
unsigned used;
[[djnz51::putchar]] int emit(int c) { output[used++] = c; return c; }
void main(void) { printf(format, -42); }
`)
	m.start()
	copy(m.slot("format"), "%d\x00")
	m.until("@halt")
	if got := string(m.slot("output")[:m.read("used")]); got != "-42" {
		t.Fatalf("got %q", got)
	}
	if _, retained := m.out.Map.FunctionBytes["private1.__print_real"]; retained || len(m.out.Image) > 1800 {
		t.Fatalf("integer formatting retained float conversion: %d bytes", len(m.out.Image))
	}
}

func TestVprintfPromotedFloat(t *testing.T) {
	m := deviceMachine(t, "efm8lb11f16e", `
#include <stdio.h>
char output[12];
unsigned used;
[[djnz51::putchar]] int emit(int c) { output[used++] = c; return c; }
void forward(const char *fmt, ...) {
    va_list args, copy;
    va_start(args, fmt);
    va_copy(copy, args);
    vprintf(fmt, copy);
    va_end(copy);
    va_end(args);
}
void main(void) { forward("%d %.2f", 42, (__float24)1.25); }
`)
	m.start()
	m.until("@halt")
	if got := string(m.slot("output")[:m.read("used")]); got != "42 1.25" {
		t.Fatalf("got %q", got)
	}
}

func TestPrintfFloat(t *testing.T) {
	m := deviceMachine(t, "efm8lb11f16e", `
#include <stdio.h>
volatile double input;
char format[20];
unsigned char output[320];
volatile int result;
unsigned used;
[[djnz51::putchar]] static int write_byte(int c) {
    if (c == '!' || used >= sizeof output) return EOF;
    output[used++] = c;
    return c;
}
void main(void) {
    if (format[1] == 'L') result = printf(format, (long double)input, 42);
    else result = printf(format, input, 42);
}
`)
	check := func(bits uint64, format, want string, count int) {
		t.Helper()
		m.start()
		m.write("input", bits)
		copy(m.slot("format"), format+"\x00")
		m.until("@halt")
		got := string(m.slot("output")[:m.read("used")])
		if got != want || int(int16(m.read("result"))) != count {
			t.Errorf("%012x %s got %q (%d), want %q (%d)", bits, format, got, int16(m.read("result")), want, count)
		}
	}
	for _, tc := range []struct {
		bits         uint64
		format, want string
	}{
		{0, "%g", "0"},
		{refFloat(-1.25, doubleShift), "%Le %d", "-1.250000e+00 42"},
		{refFloat(1.25, doubleShift), "%.1f", "1.2"},
		{refFloat(1.25, doubleShift) + 1, "%.1f", "1.3"},
		{1 << 47, "%F", "-0.000000"},
		{255 << 39, "%E", "INF"},
		{255<<39 | 1, "%f", "nan"},
		{1, "%a", "0x0.0000000002p-126"},
		{refFloat(1.5, doubleShift), "%A", "0X1.8P+0"},
		{refFloat(1.5, doubleShift), "%.0a", "0x2p+0"},
		{refFloat(2.5, doubleShift), "%.0f", "2"},
		{refFloat(3.5, doubleShift), "%.0f", "4"},
		{refFloat(999.75, doubleShift), "%.3G", "1E+03"},
		{refFloat(12.34, doubleShift), "%lf %d", "12.340000 42"},
		{refFloat(0.0001, doubleShift), "%.1g", "0.0001"},
		{refFloat(0.00001, doubleShift), "%.1g", "1e-05"},
	} {
		check(tc.bits, tc.format, tc.want, len(tc.want))
	}
	check(0, "%f!", "0.000000", -1)
	check(0, "%.255f", fmt.Sprintf("%.255f", 0.0), 257)
	check(0, "%.256f", "", -1)
	// Every finite 48-bit value is exact in binary64. Use Go's decimal
	// conversion as an independent reference, including both exponent limits.
	rng := rand.New(rand.NewSource(51))
	values := []uint64{1, 1<<39 - 1, 1 << 39, 255<<39 - 1}
	for range 12 {
		values = append(values, rng.Uint64()&0xffffffffffff)
	}
	for _, bits := range values {
		if bits>>39&255 == 255 {
			continue
		}
		for _, format := range []string{"%f", "%.13e", "%.7g"} {
			want := fmt.Sprintf(format, decodeFloat(bits, doubleShift))
			check(bits, format, want, len(want))
		}
	}
}

func TestStdioConstantFormat(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", `
#include <stdio.h>
volatile unsigned char ch, limit;
unsigned char output[4], used;
volatile int count;
[[djnz51::putchar]] static int write_byte(int c) {
    if (used == limit) return EOF;
    output[used++] = c;
    return c;
}
void main(void) {count = printf("x=%c", ch);}
`)
	if len(m.out.Image) > 300 {
		t.Fatalf("format interpreter retained: %d bytes", len(m.out.Image))
	}
	for i := 0; i <= 3; i++ {
		m.start()
		m.write("ch", 'Q')
		m.write("limit", uint64(i))
		m.until("@halt")
		want := -1
		if i == 3 {
			want = 3
		}
		if got := string(m.slot("output")[:m.read("used")]); got != "x=Q"[:i] || int(int16(m.read("count"))) != want {
			t.Fatalf("limit %d: %q, return %d", i, got, m.read("count"))
		}
	}
}

// Constant format dispatch benefits from peeling, but expanding the
// output loop duplicates a call and an EOF check for every character.
func TestStdioMixedTableLoops(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", `
#include <stdio.h>
volatile unsigned char ch, limit;
unsigned char output[32], used;
[[djnz51::putchar]] static int write_byte(int c) {
    if (used == limit) return EOF;
    output[used++] = c;
    return c;
}
void main(void) {
    printf("x=%c", ch);
    puts("abcdefghijklmnop");
}
`)
	if len(m.out.Image) > 250 {
		t.Fatalf("expected specialized printf and a compact puts loop: %d bytes", len(m.out.Image))
	}
	const want = "x=Qabcdefghijklmnop\n"
	for limit := 3; limit <= len(want); limit++ {
		m.start()
		m.write("ch", 'Q')
		m.write("limit", uint64(limit))
		m.until("@halt")
		if got := string(m.slot("output")[:m.read("used")]); got != want[:limit] {
			t.Fatalf("limit %d: got %q, want %q", limit, got, want[:limit])
		}
	}
}

// The transport can resume after a rejected byte. Each puts must stop
// immediately on EOF, even when the next byte would succeed.
func TestPutsEarlyError(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", `
#include <stdio.h>
volatile unsigned char reject;
unsigned char used, output[16], failed;
[[djnz51::putchar]] int send(int c) {
    if ((unsigned char)c == reject) return EOF;
    output[used++] = c;
    return (unsigned char)c;
}
void main(void) {
    failed = puts("abc") == EOF;
    failed += puts("xyz") == EOF;
}`)
	for _, tc := range []struct {
		reject byte
		output string
		failed uint64
	}{
		{'b', "axyz\n", 1}, {'z', "abc\nxy", 1}, {'\n', "abcxyz", 2}, {0, "abc\nxyz\n", 0},
	} {
		m.start()
		m.write("reject", uint64(tc.reject))
		m.until("@halt")
		if got := string(m.slot("output")[:m.read("used")]); got != tc.output || m.read("failed") != tc.failed {
			t.Fatalf("reject %q: got %q, %d failures", tc.reject, got, m.read("failed"))
		}
	}
}

func TestStdioInputOutput(t *testing.T) {
	m := deviceMachine(t, "efm8sb10f8g", `
#include <stdio.h>
volatile int input, result;
volatile unsigned char output;
[[djnz51::getchar]] static int read_byte(void){return input;}
[[djnz51::putchar]] static int write_byte(int c){
    output=(unsigned char)c;
    return (unsigned char)c;
}
void main(void){
    int (*read)(void)=getchar;
    int ch=read();
    result=ch==EOF ? EOF : putchar(ch);
}`)
	for _, n := range []uint64{0, 42, 255, 65535} {
		m.start()
		m.write("input", n)
		m.until("@halt")
		if m.read("result") != n || n != 65535 && m.read("output") != n {
			t.Fatalf("input %d result %d output %d", n, m.read("result"), m.read("output"))
		}
	}
}

// Check the private literal formatter against an independent decimal
// conversion. Every finite target double is exactly representable in Go.
func TestFixedLiteralRounding(t *testing.T) {
	for _, precision := range []int{0, 3, 15, 165, 255} {
		format := fmt.Sprintf("%%1.%df", precision)
		m := deviceMachine(t, "efm8bb31f64g", fmt.Sprintf(`
#include <stdio.h>
volatile double value;
unsigned char output[320]; unsigned used; int count;
[[djnz51::putchar]] int emit(int c){output[used++]=c;return c;}
void main(void){count=printf("%s",value);}`, format))
		values := []uint64{0, 1, 1 << 47, 1<<39 - 1, 1 << 39, 255<<39 - 1}
		for _, v := range []float64{0.5, 1.5, 2.5, 0.0001, -0.0625, 9.9999, 99.5, 999.9999, 1.0625, 1.1875} {
			values = append(values, refFloat(v, doubleShift))
		}
		rng := rand.New(rand.NewSource(201))
		for range 16 {
			values = append(values, rng.Uint64()&0xffffffffffff)
		}
		for _, bits := range values {
			if bits>>39&255 == 255 {
				continue
			}
			m.start()
			m.write("value", bits)
			m.until("@halt")
			want := fmt.Sprintf(format, decodeFloat(bits, doubleShift))
			if got := string(m.slot("output")[:m.read("used")]); got != want || m.read("count") != uint64(len(want)) {
				t.Fatalf("%s(%x) got %q want %q", format, bits, got, want)
			}
		}
	}
}

func TestFixedLiteralStream(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
#include <stdio.h>
volatile double x,y,z;
volatile unsigned char limit;
unsigned char output[32], used;
int count;
[[djnz51::putchar]] int emit(int c) {
    if (used == limit) return EOF;
    output[used++] = c;
    return c;
}
void main(void) { count=printf("%.0f/%.2f/%f", x,y,z); }`)
	if size := len(m.out.Image); size > 1400 {
		t.Fatalf("fixed literal output uses %d bytes", size)
	}
	const want = "2/-inf/nan"
	for limit := 0; limit <= len(want); limit++ {
		m.start()
		m.write("limit", uint64(limit))
		m.write("x", refFloat(2.5, doubleShift))
		m.write("y", 511<<39)
		m.write("z", 255<<39|1)
		m.until("@halt")
		count := -1
		if limit == len(want) {
			count = limit
		}
		if got := string(m.slot("output")[:m.read("used")]); got != want[:limit] || int(int16(m.read("count"))) != count {
			t.Fatalf("limit %d got %q count %d", limit, got, int16(m.read("count")))
		}
	}
}

func TestStringFieldOutput(t *testing.T) {
	m := deviceMachine(t, "efm8lb11f16e", `
#include <stdio.h>
char format[16], output[16], buffer[4];
volatile unsigned char reject;
unsigned used;
int written, total;
[[djnz51::putchar]] int emit(int c) {
    if (c == reject) return EOF;
    output[used++] = c;
    return c;
}
void main(void) {
    written = printf(format, "abcd");
    total = snprintf(buffer, sizeof buffer, format, "abcd");
}`)
	for _, tc := range []struct{ format, want string }{
		{"%s", "abcd"}, {"%.0s", ""}, {"%.2s", "ab"}, {"%2s", "abcd"}, {"%6s", "  abcd"},
		{"%-6s", "abcd  "}, {"%5.2s", "   ab"}, {"%-5.2s", "ab   "}, {"%3.0s", "   "},
	} {
		for _, reject := range []byte{0, 'b', ' '} {
			m.start()
			copy(m.slot("format"), tc.format+"\x00")
			m.write("reject", uint64(reject))
			m.until("@halt")
			want, n := tc.want, uint64(len(tc.want))
			if k := strings.IndexByte(want, reject); k >= 0 {
				want, n = want[:k], 65535
			}
			got := string(m.slot("output")[:m.read("used")])
			if got != want || m.read("written") != n {
				t.Fatalf("%s reject %q: got %q count %d", tc.format, reject, got, m.read("written"))
			}
			buf := tc.want[:min(3, len(tc.want))] + "\x00"
			if string(m.slot("buffer")[:len(buf)]) != buf || m.read("total") != uint64(len(tc.want)) {
				t.Fatalf("%s buffer %q count %d", tc.format, m.slot("buffer"), m.read("total"))
			}
		}
	}
}
