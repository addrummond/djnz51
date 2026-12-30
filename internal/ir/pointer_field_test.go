package ir

import (
	"reflect"
	"strings"
	"testing"
)

func TestPointerFieldLayout(t *testing.T) {
	const header = `
		typedef struct {
			int kind;
			const unsigned char *str;
			signed char shift;
			unsigned char current_col;
		} render_feature_t;
		extern render_feature_t features[1];
		static_assert(sizeof(features)==6);
	`
	p, err := ParseUnits(pair(header+`
		unsigned char glyphs[2];
		unsigned char result;
		void main() {
			features[0].str=glyphs;
			++features[0].str;
			result=*features[0].str;
			result+=features[0].str[0];
		}
	`, header+"render_feature_t features[1];"))
	if err != nil {
		t.Fatal(err)
	}
	features := p.Objects[1]
	want := []string{"features.kind", "features.str", "features.shift", "features.current_col"}
	if features.Size != 6 || !reflect.DeepEqual(features.Members, want) {
		t.Fatal(features)
	}
	var loads int
	for _, i := range p.Funcs[0].Code {
		if i.Op == OpIndLoad {
			loads++
		}
	}
	if loads != 2 {
		t.Fatal(p.Funcs[0].Code)
	}
}

func TestPointerFieldDiagnostics(t *testing.T) {
	const header = `typedef struct { const char *s; int n; } F;`
	for _, tc := range [][2]string{
		{"F a[20000];void main(){}", "65535 bytes"},
		{"F a[1];void main(){a[1].n=3;}", "index zero"},
		{"F a[1];void main(){a[0].s[0]=3;}", "const"},
		{"F a[1];void main(){*a[0].s=3;}", "const"},
		{"F a[1];void main(){*a[0].n=3;}", "pointer field"},
		{"struct S { volatile _Bool *n; };struct S s;void main(){_Bool *p=s.n;}", "discards volatile"},
	} {
		if _, err := Parse([]byte(header + tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s got %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestMutablePointerFieldStores(t *testing.T) {
	p := mustParseIR(t, `
		struct S { char *p; };
		struct S object;
		char bytes[2];
		void main(){
			object.p=bytes;
			*object.p=5;
			object.p[1]=6;
		}
	`)
	stores := 0
	for _, i := range p.Funcs[0].Code {
		if i.Op == OpIndStore {
			stores++
		}
	}
	if stores != 2 {
		t.Fatal(p.Funcs[0].Code)
	}
}

func TestStoredPointerExecution(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 static const char table[]={1,2,3};
 char *out;
 const char *in;
 char result;
 void copy(){*out++=*in++; *out=*in;}
 void main(){char a[2];in=table+1;out=a;copy();result=a[0]+a[1];}
 `))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 5 {
		t.Fatal(err, m.mem)
	}
}

func TestBoolMemberAddress(t *testing.T) {
	mustParseIR(t, `
		struct Flags { bool active; _Bool *p; }; struct Flags flags;
		void main() {
			flags.p = &flags.active;
			*flags.p = 256;
		}
	`)
	for _, src := range []string{
		"bool flag; unsigned char *p=&flag;",
		"unsigned char c; bool *p=&c;",
		"bool b; const bool *p=&b; *p=1;",
		"struct Flags s; unsigned char *p=&s.flag;",
	} {
		if _, err := Parse([]byte("struct Flags { bool flag; }; void main(){" + src + "}")); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
