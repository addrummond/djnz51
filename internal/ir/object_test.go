package ir

import (
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestObjectLayoutAndAliases(t *testing.T) {
	p := mustParseIR(t, `
		struct Buffer { unsigned char low, mid; unsigned int count; _Bool active; };
		static struct Buffer data;
		static struct Buffer *const p = &data;
		static unsigned char value;
		static unsigned char *const q = &value;
		static unsigned char samples[16];
		static _Bool flag;
		void main(void) {
			p->low = 255;
			data.low++;
			if (p->low == 0) ++p->mid;
			p->count = 255;
			++data.count;
			*q = p->mid;
			++*q;
			samples[*q] = p->count >> 8;
			flag = data.count;
			p->active = flag;
			value = samples[value];
		}`)
	want := []Object{{Name: "data", Members: []string{"data.low", "data.mid", "data.count", "data.active"}, Size: 5},
		{Name: "samples", Members: []string{"samples"}, Size: 16, Array: true}}
	if !reflect.DeepEqual(p.Objects, want) || len(p.Globals) != 7 || !p.Bools["flag"] || !p.Bools["data.active"] {
		t.Fatalf("unexpected object layout: %+v", p)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["data.low"] != 0 || m.mem["data.mid"] != 1 || m.mem["data.count"] != 256 || m.mem["data.active"] != 1 || m.arrays["samples"][2] != 1 || m.mem["value"] != 1 {
		t.Fatal(m.mem, m.arrays)
	}
}

func TestBooleanCoercion(t *testing.T) {
	p := mustParseIR(t, `
		_Bool flag;
		int result;
		_Bool active(void) {return 256;}
		void main(void){
			flag = -256;
			result = flag + active();
			flag = 0;
			result = result + flag;
			flag = 2 < 1;
		}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 2 || m.mem["flag"] != 0 {
		t.Fatal(m.mem)
	}
}

func TestVolatileArrayIndex(t *testing.T) {
	p := mustParseIR(t, `
		volatile unsigned char index;
		volatile unsigned char data[5];
		void main(void){index=2; ++data[index];}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"index", true, 2}, {"index", false, 2}, {"data[2]", false, 0}, {"data[2]", true, 1}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatal(m.trace)
	}
}

func TestExternalAggregate(t *testing.T) {
	const tag = "struct S {unsigned int count;};"
	p, err := ParseUnits(pair(tag+`
		extern struct S s;
		extern unsigned char bytes[3];
		static struct S *ptr = &s;
		void main(void){ptr->count=2;bytes[s.count]=55;}`, tag+`
		struct S s;
		unsigned char bytes[3];`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.arrays["bytes"][2] != 55 {
		t.Fatal(m.arrays)
	}
	if _, err := ParseUnits(pair(tag+"extern struct S s; void main(void){}", "struct S { unsigned char count; }; struct S s;")); err == nil {
		t.Fatal("incompatible struct definitions accepted")
	}
}

func TestObjectDiagnostics(t *testing.T) {
	const alias = "char a; static char *const p=&a; "
	for _, tc := range [][2]string{
		{alias + "void main(void){p=&a;}", "pointer reassignment"},
		{alias + "void main(void){a=p;}", "escape"},
		{alias + "void main(void){*p++;}", "pointer increment"},
		{"char a; static int *p=&a; void main(void){}", "incompatible pointer"},
		{"struct S {int a; char a;}; void main(void){}", "duplicate field"},
		{"struct S {int a;}; struct S s; void main(void){s.b=1;}", "unknown field"},
		{"struct S s; void main(void){}", "unknown struct tag"},
		{"char a[65536UL]; void main(void){}", "array size"},
		{"int a[32768U]; void main(void){}", "array size"},
		{"char a[2]; void main(void){a=1;}", "expected"},
	} {
		if _, err := Parse([]byte(tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%q: got %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestVerifyArrayMetadata(t *testing.T) {
	for _, bad := range []Object{
		{Name: "data", Array: true, Size: 5},
		{Name: "data", Array: true, Size: 0, Members: []string{"data"}},
		{Name: "data", Size: 1, Members: []string{"data.unknown"}},
	} {
		p := mustParseIR(t, "char data[4];void main(void){data[1]=3;}")
		p.Objects[0] = bad
		if err := p.Verify(); err == nil {
			t.Fatalf("accepted invalid array %+v", bad)
		}
	}
}

func TestSamplingIR(t *testing.T) {
	src, err := cpp.Process("../../benchmarks/sampling.c", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(mustParseIR(t, string(src)))
	check := func(reading uint64, status uint64) {
		t.Helper()
		m.mem["reading"] = reading
		got, err := m.run("process_reading")
		if err != nil || got != status {
			t.Fatalf("sample %d returned %d, %v, want %d", reading, got, err, status)
		}
	}
	check(400, 0)
	if m.mem["adcbuf.count"] != 0 {
		t.Fatal(m.mem)
	}
	m.mem["adcbuf.low"], m.mem["adcbuf.mid"] = 255, 255
	check(401, 0)
	if m.mem["adcbuf.count"] != 1 || m.mem["adcbuf.high"] != 1 || m.mem["adcbuf.mid"] != 0 || m.mem["adcbuf.low"] != 49 || m.mem["adcbuf.max_scaled"] != 50 {
		t.Fatal(m.mem)
	}
	check(982, 3)
	check(320, 2)
	m.mem["adcbuf.count"] = 65535
	check(500, 1)
	if m.mem["adcbuf.count"] != 0 || m.mem["adcbuf.status"] != 1 {
		t.Fatal(m.mem)
	}
}

func TestNestedStruct(t *testing.T) {
	p := mustParseIR(t, `
		typedef struct { unsigned char high, mid, low; } total_t;
		typedef struct { unsigned char max_scaled; volatile total_t tot; unsigned int count; } adcbuf_t;
		adcbuf_t buf;
		static adcbuf_t *p=&buf;
		unsigned long result;
		static_assert(sizeof(adcbuf_t)==6);
		void main() {
			p->tot.high=1;
			buf.tot.mid=2;
			++buf.tot.low;
			result=((unsigned long)p->tot.high<<16)|((unsigned int)buf.tot.mid<<8)|buf.tot.low;
		}
	`)
	want := []string{"buf.max_scaled", "buf.tot.high", "buf.tot.mid", "buf.tot.low", "buf.count"}
	if !reflect.DeepEqual(p.Objects[0].Members, want) || p.Objects[0].Size != 6 ||
		!p.Globals[1].Volatile || p.Globals[4].Volatile {
		t.Fatal(p.Objects, p.Globals)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 0x10201 {
		t.Fatal(m.mem)
	}
}

func TestNestedStructDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"struct X { S s; int s; };void main(){}", "duplicate field"},
		{"struct X { S s; };struct X x; void main(){x.s.bad=1;}", "unknown field"},
	} {
		if _, err := Parse([]byte("typedef struct { int value; } S;" + tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("got %v, want %s", err, tc[1])
		}
	}
}

func TestSharedAnonymousTypedef(t *testing.T) {
	const header = "typedef struct { int x; } Sample; extern Sample s;"
	_, err := ParseUnits(pair("struct Other {char z;};"+header+" void main(){s.x=2;}", header+" Sample s;"))
	if err != nil {
		t.Fatal(err)
	}
}
