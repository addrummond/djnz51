package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestLocalBlockLifetimes(t *testing.T) {
	f := ir.Func{
		Locals: []ir.Global{
			{Name: "first", Type: ir.Byte},
			{Name: "loop", Type: ir.Ulong},
			{Name: "body", Type: ir.Byte},
			{Name: "port", Type: ir.Byte, Volatile: true},
			{Name: "field", Type: ir.Byte},
			{Name: "escaped", Type: ir.Byte},
		},
		Objects: []ir.Object{{Name: "object", Members: []string{"field"}, Size: 1}},
		Code: []ir.Inst{
			{Op: ir.OpStore, Name: "first"},
			{Op: ir.OpLoad, Name: "first"},
			{Op: ir.OpJmp, Target: 3},
			{Op: ir.OpStore, Name: "loop"},
			{Op: ir.OpLoad, Name: "loop"},
			{Op: ir.OpJz, Target: 8},
			{Op: ir.OpStore, Name: "body"},
			{Op: ir.OpJmp, Target: 4},
			{Op: ir.OpStore, Name: "port"},
			{Op: ir.OpStore, Name: "field"},
			{Op: ir.OpStore, Name: "escaped"},
			{Op: ir.OpAddr, Name: "escaped"},
			{Op: ir.OpRet},
		},
	}
	parts := frameParts(f)
	if parts["loop"].first != "first" || parts["first"].size != 4 {
		t.Fatalf("expected shared four-byte slot: %v", parts)
	}
	for _, name := range []string{"body", "port", "field", "escaped"} {
		if parts[name].first != name {
			t.Fatalf("unsafe reuse for %s: %v", name, parts)
		}
	}
}

func TestUpperStackReusesSelection(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char x; void main(void){x++;}"))
	if err != nil {
		t.Fatal(err)
	}
	memo := &searchMemo{stats: new(BuildStats)}
	m, _, _, err := memo.layoutSearch(p, nil, true, 2, bankPlan{}, p)
	if err != nil {
		t.Fatal(err)
	}
	if m.StackBase < 128 || m.HelperStack != 2 || !stackFits(m) {
		t.Fatalf("incorrect upper stack reservation: %+v", m)
	}
	if calls := memo.stats.selection.calls.Load(); calls != 1 {
		t.Fatalf("selected instructions %d times for unchanged DATA placement", calls)
	}
}

func TestUpperStackFreesDirectStorage(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char buf[119]; void main(){buf[0]=1;buf[1]=2;buf[2]=3;}"))
	if err != nil {
		t.Fatal(err)
	}
	direct, err := (*searchMemo)(nil).emitStack(p, false, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	best, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if best.Map.StackBase < 128 || !stackFits(best.Map) || best.Map.Locations["buf"].Space != place.DATA || len(best.Image) >= len(direct.Image) {
		t.Fatalf("sizes %d vs %d, map %+v", len(best.Image), len(direct.Image), best.Map)
	}
}

func TestBranchLocalStorage(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	void main() {
		for (;;) {
			if (command == 3) { for (;;) {} }
			if (sample & 1) {
				unsigned char a = sample;
				response = a + 1;
			} else {
				unsigned int b = 512 + sample;
				response = b >> 2;
			}
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := out.Map.Locations["@main.0.a"], out.Map.Locations["@main.1.b"]
	if a.Space != place.DATA || a != b {
		t.Fatal(out.Map.Locations)
	}
	runStorage(t, src, out, []byte{0, 1, 252, 255}, []byte{128, 2, 191, 0})
}

func TestFrameLiveAcrossBlockWords(t *testing.T) {
	f := ir.Func{Locals: []ir.Global{{Name: "x", Type: ir.Byte}, {Name: "y", Type: ir.Byte}, {Name: "z", Type: ir.Byte}}}
	for b := range 131 {
		switch b {
		case 0:
			f.Code = append(f.Code, ir.Inst{Op: ir.OpStore, Name: "x"})
		case 64:
			f.Code = append(f.Code, ir.Inst{Op: ir.OpStore, Name: "y"})
		case 129:
			f.Code = append(f.Code, ir.Inst{Op: ir.OpLoad, Name: "x"})
		case 130:
			f.Code = append(f.Code, ir.Inst{Op: ir.OpStore, Name: "z"})
		}
		f.Code = append(f.Code, ir.Inst{Op: ir.OpJmp, Target: len(f.Code) + 1})
	}
	f.Code = append(f.Code, ir.Inst{Op: ir.OpRet})
	parts := frameParts(f)
	if parts["y"].first == "x" || parts["z"].first != "x" {
		t.Fatalf("incorrect slot sharing: %v", parts)
	}
}
