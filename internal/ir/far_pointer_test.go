package ir

import (
	"bytes"
	"strings"
	"testing"
)

func TestFarPointerSizeLimit(t *testing.T) {
	const valid = `static_assert(sizeof(void *[21845U]) == 65535U);`
	if err := CheckUnitWithPointers(Unit{Source: []byte(valid)}, true); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`static_assert(sizeof(void *[21846U]));`,
		`static_assert(sizeof(void *[65535U][65535U][65535U][65535U][2]));`,
	} {
		if err := CheckUnitWithPointers(Unit{Source: []byte(src)}, true); err == nil || !strings.Contains(err.Error(), "size exceeds size_t") {
			t.Fatalf("%s: %v", src, err)
		}
	}
}

func TestFarPointerStorageAndArithmetic(t *testing.T) {
	p, err := ParseUnitsWithModel(pair(`
extern unsigned data[];
unsigned *middle = &data[300];
unsigned *absolute = (unsigned *)0xfe0355UL;
unsigned *locations[] = { &data[20], &data[303] };
struct Slot { unsigned *p; unsigned char flag; };
struct Slot slot = { &data[301], 7 };
const unsigned table[320] = { [300] = 50 };
const unsigned *rom = &table[300];
struct Grid { unsigned header; unsigned char bytes[2][400]; };
struct Grid grid = { .bytes[1][300] = 6 };
unsigned char *cell = &grid.bytes[1][300];
static_assert(sizeof(void *) == 3 && sizeof(locations) == 6 && sizeof(slot) == 4);
static_assert(__djnz51_offsetof(struct Slot, flag) == 3);
volatile int step;
unsigned result;
unsigned long raw;
unsigned *before(unsigned *p, int n) { return p + n; }
void main(void) {
    unsigned *p = before(middle, step);
    unsigned **pp = locations + 1;
    p[step] += 3;
    result = p[step] + *p + **pp + *slot.p + slot.flag + (middle - p) + *rom + *cell;
    raw = (unsigned long)absolute;
}
`, `
unsigned data[450] = { [294] = 10, [297] = 20, [301] = 30, [303] = 40 };
`), nil, MemoryModel{FarPointers: true})
	if err != nil {
		t.Fatal(err)
	}
	if !p.FarPointers || !bytes.Equal(p.Initial["absolute"], []byte{0x55, 0x03, 0xfe}) {
		t.Fatal(p.FarPointers, p.Initial["absolute"])
	}
	m := newMachine(p)
	m.mem["step"] = 65533
	if _, err := m.run("main"); err != nil || m.mem["result"] != 169 || m.mem["raw"] != 0xfe0355 {
		t.Fatal(err, m.mem)
	}
}

func TestFarPointersWithCallbacksAndVariadicCalls(t *testing.T) {
	src := `
typedef unsigned int __djnz51_va_list;
typedef struct { unsigned *p; unsigned value; } Pair;
typedef Pair (*Choose)(unsigned *);
static_assert(sizeof(Choose) == 2 && sizeof(Choose *) == 3);
static_assert(sizeof(__djnz51_va_list) == 3);
Pair direct(unsigned *p) { Pair pair = { p, *p }; return pair; }
Pair next(unsigned *p) { Pair pair = { p + 1, p[1] }; return pair; }
Choose choices[2] = { direct, next };
Choose *active = choices;
volatile unsigned char selector;
unsigned read(int n, ...) {
    __djnz51_va_list cursor;
    __djnz51_va_start(cursor, n);
    unsigned *p = __djnz51_va_arg(cursor, unsigned *);
    return *p + __djnz51_va_arg(cursor, unsigned);
}
unsigned array[400] = { [301] = 12 };
unsigned result;
void main(void) {
    Pair pair = active[selector](&array[300]);
    result = read(0, pair.p, pair.value);
}
`
	p, err := ParseUnitsWithModel([]Unit{{Source: []byte(src)}}, nil, MemoryModel{FarPointers: true})
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	m.mem["selector"] = 1
	if _, err := m.run("main"); err != nil || m.mem["result"] != 24 {
		t.Fatal(err, m.mem)
	}
}

func TestVariadicCallbackABI(t *testing.T) {
	src := `typedef unsigned int __djnz51_va_list;
 typedef struct {int x;int y;} Pair;
 typedef Pair (*Fn)(const int *,...);
 typedef int (*Op)(int);
 int plus(int x){return x+1;}
 Pair f(const int *v,...){
 __djnz51_va_list ap; __djnz51_va_start(ap,v);
 int n=__djnz51_va_arg(ap,Op)(*v);
 Pair p={n,__djnz51_va_arg(ap,int)};
 return p;
 }
 Pair g(const int *v,...){Pair p={*v,0};return p;}
 Fn table[]={f,g};
 volatile unsigned char index;
 int value=17, result;
 void main(void){Pair p=table[index](&value,plus,24);result=p.x+p.y;}`
	for _, far := range []bool{false, true} {
		p, err := ParseUnitsWithModel([]Unit{{Source: []byte(src)}}, nil, MemoryModel{FarPointers: far})
		if err != nil {
			t.Fatal(err)
		}
		for j, want := range []uint64{42, 17} {
			m := newMachine(p)
			m.mem["index"] = uint64(j)
			if _, err := m.run("main"); err != nil || m.mem["result"] != want {
				t.Fatal(far, j, err, m.mem["result"])
			}
		}
	}
}
