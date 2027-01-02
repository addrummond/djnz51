package ir

import (
	"errors"
	"strings"
	"testing"
)

func TestIndexUnit(t *testing.T) {
	const source = `typedef unsigned int word;
struct Data { word count; };
static word global;
int f(struct Data *d, word a) {
  word n = a;
  { int n = 2; global = n; }
  return d->count + n;
}
int bad(void) { return missing; }`
	for _, far := range []bool{false, true} {
		u := Unit{"main.c", []byte(source)}
		x, err := IndexUnit(u, MemoryModel{FarPointers: far}, 0)
		var diagnostic Diagnostic
		if !errors.As(err, &diagnostic) || diagnostic.At.Line != 9 || err.Error() != CheckUnitWithPointers(u, far).Error() {
			t.Fatal(err)
		}
		resolved := map[int]int{}
		for use, id := range x.Uses {
			if use.Text == "n" || use.Text == "count" {
				resolved[use.Line*100+use.Col] = id.Line
			}
		}
		if resolved[625] != 6 || resolved[713] != 2 || resolved[721] != 5 {
			t.Fatal(x.Uses)
		}
		var checked int
		for id, info := range x.Declarations {
			switch id.Text {
			case "d":
				width := 2
				if far {
					width = 3
				}
				if info.Width != width || x.Members[info.Record]["count"].Line != 2 {
					t.Fatal(info)
				}
				checked++
			case "word":
				if !info.Alias || info.Width != 2 || info.Type != "unsigned int" {
					t.Fatal(info)
				}
				checked++
			case "f":
				if len(info.Parameters) != 2 || !strings.Contains(info.Parameters[0], "Data") {
					t.Fatal(info)
				}
				checked++
			case "global":
				if !info.Static {
					t.Fatal(info)
				}
				checked++
			}
		}
		if checked != 4 {
			t.Fatal(x.Declarations)
		}
	}
}
