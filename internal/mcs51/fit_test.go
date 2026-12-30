package mcs51

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestRetryOnlyAfterRAMFailure(t *testing.T) {
	const src = `
 [[djnz51::xdata]] volatile unsigned char x[2041];
 [[djnz51::xdata]] volatile unsigned char y0,y1,y2,y3,y4,y5,y6;
 volatile unsigned char a[37], b[85], c[110];
 void main(void){
  x[0]=y0=y1=y2=y3=y4=y5=y6=1;
  a[36]=11;b[84]=12;c[109]=19;
  x[0]=a[36]+b[84]+c[109];
 }`
	dev, _ := target.Parse("efm8ub2")
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	memo := &searchMemo{target: dev}
	if _, _, _, err := memo.layoutSearch(p, nil, false, 0, bankPlan{}, p); !errors.Is(err, errPlacement) {
		t.Fatalf("expected greedy failure, got %v", err)
	}
	m := deviceMachine(t, "efm8ub2", src)
	for n, space := range map[string]string{"a": "IDATA", "b": "IDATA", "c": "DATA"} {
		if got := m.out.Map.Locations[n].Space.String(); got != space {
			t.Fatal(n, got)
		}
	}
	m.start()
	m.until("@halt")
	if got := m.slot("x")[0]; got != 42 {
		t.Fatal(got)
	}
}

// Each switch arm needs just two buffers at once. The layout must satisfy
// all sixteen pairs with a single address for each of the ten buffers.
func TestFitLargeOverlayGraph(t *testing.T) {
	sizes := []int{200, 500, 700, 300, 300, 200, 600, 700, 600, 600}
	edges := [][2]int{{1, 0}, {3, 0}, {3, 1}, {4, 0}, {4, 1}, {5, 0}, {5, 2}, {5, 3}, {5, 4}, {6, 3}, {6, 4}, {7, 3}, {7, 4}, {8, 1}, {8, 5}, {9, 5}}
	var src strings.Builder
	src.WriteString("[[djnz51::xdata]] volatile unsigned char reserved[948]; volatile unsigned char input,result; void main(void){reserved[0]=input;")
	for j, size := range sizes {
		fmt.Fprintf(&src, "volatile unsigned char a%d[%d];", j, size)
	}
	src.WriteString("switch(input){")
	for j, e := range edges {
		fmt.Fprintf(&src, "case %d: a%d[0]=17; a%d[0]=25; result=a%d[0]+a%d[0]; break;", j, e[0], e[1], e[0], e[1])
	}
	src.WriteString("}}")
	dev, _ := target.Parse("efm8ub2")
	p, err := ir.Parse([]byte(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	memo := &searchMemo{target: dev}
	if _, err := memo.emitBanked(p, false, nil, nil, false, nil, 0, true, 0, bankPlan{}); !errors.Is(err, errPlacement) {
		t.Fatalf("expected ordinary layout to fail, got %v", err)
	}
	m := deviceMachine(t, "efm8ub2", src.String())

	if end := m.out.Map.Placement.ExternalEnd; end != 2048 {
		t.Fatal(end)
	}
	for j := range edges {
		m.start()
		m.write("input", uint64(j))
		m.until("@halt")
		if got := m.read("result"); got != 42 {
			t.Fatalf("edge %v yielded %d", edges[j], got)
		}
	}
}
