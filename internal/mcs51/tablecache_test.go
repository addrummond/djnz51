package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestTableReuse(t *testing.T) {
	const src = `const unsigned char a[]={1,2,3,4,5};
 const unsigned char b[]={6,7,8};
 const unsigned char c[]={9,10,11,12,13,14};
 volatile unsigned char i,result;
 void tick(){}
 void main(){ result=a[i]+b[i]+c[i]; }`
	edit := strings.NewReplacer("1,2,3", "0,255,129", "6,7,8", "0,1,0", "12,13,14", "99,88,77").Replace(src)
	for _, trial := range []bool{false, true} {
		opts := Options{Trial: trial, Interrupts: map[int]string{1: "tick"}}
		c := buildCache{dir: t.TempDir()}
		units := []ir.Unit{{Name: "test.c", Source: []byte(src)}}
		base, err := c.measure(units, opts)
		if err != nil {
			t.Fatal(err)
		}
		project, original := c.keys(units, opts)
		units[0].Source = []byte(edit)
		p, err := ir.ParseUnitsWithInterrupts(units, opts.Interrupts)
		if err != nil {
			t.Fatal(err)
		}
		indexed, lines := sourceRefs(p)
		key := linkedKey(project, indexed)
		got, hit := c.reuseLinked(key, p.Tables, lines, new(linkedTemplate))
		if !hit || equalImage(got.Image, base.Image) {
			t.Fatal("expected changed table bytes")
		}
		want, err := (*searchMemo)(nil).measureHot(p, trial)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		for _, damage := range []string{"byte", "overlap", "listing", "range"} {
			var out Output
			if !c.read(original, &out) {
				t.Fatal("missing cached image")
			}
			switch damage {
			case "byte":
				out.Image[uint32(out.Map.Code["b"])]++
			case "overlap":
				out.Map.Code["b"] = out.Map.Code["a"]
			case "listing":
				out.Listing = strings.ReplaceAll(out.Listing, "DB [", "bad [")
			case "range":
				out.Map.Code["a"] = 65535
			}
			c.write(original, out)
			if _, ok := c.reuseLinked(key, p.Tables, lines, new(linkedTemplate)); ok {
				t.Fatal("accepted damaged " + damage)
			}
			c.write(original, base)
		}
		for _, different := range []string{strings.Replace(src, "1,2,3", "1,2,3,0", 1), strings.Replace(src, "a[i]+", "a[i]-", 1)} {
			q, err := ir.ParseUnitsWithInterrupts([]ir.Unit{{Name: "test.c", Source: []byte(different)}}, opts.Interrupts)
			if err != nil {
				t.Fatal(err)
			}
			q, _ = sourceRefs(q)
			if linkedKey(project, q) == key {
				t.Fatal("missing length or IR dependency")
			}
		}
	}
}

func TestTableLiteralMerging(t *testing.T) {
	const src = `unsigned char get(const char *s){return s[0];}
 volatile unsigned char r; void main(){r=get("ab")+get("ab");}`
	c := buildCache{dir: t.TempDir()}
	var key digest
	for i, s := range []string{src, strings.ReplaceAll(src, "ab", "xy"), strings.Replace(src, "ab", "xy", 1)} {
		units := []ir.Unit{{Source: []byte(s)}}
		p, err := ir.ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		project, _ := c.keys(units, Options{})
		indexed, _ := sourceRefs(p)
		k := linkedKey(project, indexed)
		if i == 0 {
			key = k
		}
		if (i < 2) != (key == k) {
			t.Fatal("bad literal merging dependency")
		}
		got, err := c.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (*searchMemo)(nil).measureHot(p, false)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
	}
}

// A table consumed by partial evaluation has no address in the linked
// image. A payload edit to a different table can still be patched.
func TestTableReuseWithOmittedTable(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	units := []ir.Unit{{Name: "app.c", Source: []byte("const unsigned char a[]={1,2,3}; volatile unsigned char i,r; void main(){r=a[i];}")}}
	if _, err := c.measure(units, Options{}); err != nil {
		t.Fatal(err)
	}
	p, err := ir.ParseUnits(units)
	if err != nil {
		t.Fatal(err)
	}
	indexed, lines := sourceRefs(p)
	project, _ := c.keys(units, Options{})
	k := linkedKey(project, indexed)
	var src linkedTemplate
	if !c.read(k, &src) {
		t.Fatal("missing template")
	}
	src.Tables = append(src.Tables, ir.Table{Name: "removed", Data: []byte{99}})
	c.write(k, src)
	tables := append(p.Tables, ir.Table{Name: "removed", Data: []byte{99}})
	tables[0].Data[0] = 42
	got, ok := c.reuseLinked(k, tables, lines, new(linkedTemplate))
	if !ok || got.Image[uint32(got.Map.Code[tables[0].Name])] != 42 {
		t.Fatal("missed independent table edit")
	}
	tables[len(tables)-1].Data[0]++
	if _, ok := c.reuseLinked(k, tables, lines, new(linkedTemplate)); ok {
		t.Fatal("accepted a change to a missing table")
	}
}

// The table may remain in CODE through its wrapper even though the loop
// also embeds its bytes in executable instructions.
func TestTableLoopCacheEdit(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	const src = `
        volatile unsigned char output, input;
        void emit(const char *s) {
            while (*s) {
                if (*s=='!') output=input;
                else output=*s;
                ++s;
            }
        }
        void pass(const char *p){emit(p);}
        void copy(const char *s){while (*s) output=*s++;}
        void main(void){pass("ab!"); copy("0123456789abcdef");}
    `
	for _, literal := range []string{"ab!", "xy!", "x!y"} {
		units := []ir.Unit{{Name: "console.c", Source: []byte(strings.Replace(src, "ab!", literal, 1))}}
		got, err := c.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
	}
}

// Supply byte estimates directly so the cutoff is independent of layout.
func TestTableExpansionBudget(t *testing.T) {
	p, err := ir.Parse([]byte(`
        volatile unsigned char out;
        void small(const char *s){while (*s) out=*s++;}
        void medium(const char *s){while (*s) out=*s++;}
        void large(const char *s){while (*s) out=*s++;}
        void main(void){
            small("ab");
            medium("abcdefgh");
            large("abcdefghijklmnopqrstuvwx");
        }
    `))
	if err != nil {
		t.Fatal(err)
	}
	full, names := p.SpecializeTables(nil)
	if len(names) != 3 {
		t.Fatalf("expected three eligible loops, got %v", names)
	}
	variants := selectTableVariants(p, full, names,
		map[string]int{"small": 20, "medium": 20, "large": 20},
		map[string]int{"small": 16, "medium": 30, "large": 31})
	if len(variants) != 2 {
		t.Fatalf("got %d table variants, want two", len(variants))
	}
	for j, q := range variants {
		for _, f := range q.Funcs {
			if f.Name == "main" {
				continue
			}
			loop := false
			for _, i := range f.Code {
				if i.Op == ir.OpLookup {
					loop = true
				}
			}
			if want := f.Name == "large" || j == 1 && f.Name == "medium"; loop != want {
				t.Errorf("variant %d %s: retained lookup=%v, want %v", j, f.Name, loop, want)
			}
		}
	}
}

func TestPooledLiteralCache(t *testing.T) {
	const src = `volatile char output;
 void emit(const char *p) { while (*p) output=*p++; }
 void main(void) { emit("alpha message"); emit("bravo message"); emit("delta message"); }`
	c := buildCache{dir: t.TempDir()}
	short := strings.NewReplacer("alpha message", "a", "bravo message", "b", "delta message", "c").Replace(src)
	for _, s := range []string{src, short, strings.Replace(src, "bravo", "tango", 1)} {
		units := []ir.Unit{{Name: "app.c", Source: []byte(s)}}
		stats := NewBuildStats()
		want, err := (buildCache{}).measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		if n := stats.search.calls.Load(); n != 1 {
			t.Fatalf("got %d whole-program searches for a literal reader", n)
		}
		if s == short {
			if strings.Contains(want.Listing, " MOVC") {
				t.Fatal("expected specialized writes")
			}
		} else if want.Map.FunctionBytes["emit"] == 0 || want.Map.FunctionBytes["emit.base1"] != 0 {
			t.Fatal("expected a shared reader")
		}
		for _, opts := range []Options{{Listing: new(SourceListing)}, {}, {Listing: new(SourceListing)}} {
			got, err := c.measure(units, opts)
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, want)
		}
	}
}

func TestShortLiteralReader(t *testing.T) {
	const src = `volatile unsigned char result;
    void emit(const char *s) { while (*s) result = *s++; }
    void main(void) { emit("a"); emit("b"); }`
	m := buildTestImage(t, src)
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 'b' {
		t.Fatalf("last byte = %d", got)
	}
	if len(m.out.Image) > 24 || strings.Contains(m.out.Listing, " MOVC") {
		t.Fatalf("expected specialized literal writes:\n%s", m.out.Listing)
	}
}

func TestReaderCostsRequireEvaluation(t *testing.T) {
	const src = `volatile unsigned char result;
	void emit(const char *s) { while (*s) result=*s++; }
	void main(void) { __djnz51_consteval_assert(1); emit("a"); emit("b"); }`
	m := buildTestImage(t, src)
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 'b' {
		t.Fatalf("last byte = %d", got)
	}
	for _, expr := range []string{"0", "result"} {
		_, err := Compile([]byte(strings.Replace(src, "assert(1)", "assert("+expr+")", 1)), false)
		if err == nil || !strings.Contains(err.Error(), "compile-time assertion") {
			t.Fatalf("assert(%s): %v", expr, err)
		}
	}
}
