package listing

import (
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/place"
)

func TestMemoryAccounting(t *testing.T) {
	m := mcs51.Map{
		Placement: place.Result{DirectEnd: 33, Locations: map[string]place.Location{
			"buffer":   {Space: place.DATA, Address: 8},
			"a":        {Space: place.BIT, Address: 0},
			"b":        {Space: place.BIT, Address: 1},
			"#stack":   {Space: place.IDATA, Address: 128},
			"other":    {Space: place.IDATA, Address: 133},
			"external": {Space: place.XDATA, Address: 0},
			"part":     {Space: place.XDATA, Address: 3},
		}},
		StorageBytes: map[string]int{"buffer": 24, "other": 2, "external": 8, "part": 5},
		Overlays:     map[string]string{"part": "external"},
		Frames:       map[string]int{"f": 4, "g": 3}, FrameBase: map[string]int{"f": 33, "g": 33},
		RAM: 37, StackBase: 128, Stack: 5,
		Code: map[string]int{"values": 9},
	}
	rows := []instruction{
		{PC: 0, Bytes: "02 00 06", Op: "LJMP"},
		{PC: 6, Bytes: "74 03", Op: "MOV", Owner: "main"},
		{PC: 8, Bytes: "22", Op: "RET", Owner: "main"},
		{PC: 9, Bytes: "23", Op: "DB 0x23"},
	}
	got := map[string]region{}
	for _, r := range buildMemory(m, rows).Regions {
		got[r.Name] = r
		if r.Capacity == 0 {
			continue
		}
		base := 0
		if r.Name == "IDATA" {
			base = 128
		}
		next := base
		for _, b := range r.Blocks {
			if b.Start != next || b.Size <= 0 {
				t.Fatalf("%s at %d: %+v", r.Name, next, b)
			}
			next += b.Size
		}
		if next != base+r.Capacity {
			t.Fatalf("%s ends at %d", r.Name, next)
		}
	}
	for name, want := range map[string]int{"DATA": 37, "IDATA": 7, "XDATA": 8, "CODE": 7} {
		if got[name].Used != want {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	if b := got["Shared slots"].Blocks; len(b) != 2 || b[1].Start != 3 || b[1].Size != 5 || b[1].Kind != "XDATA · reuses external" {
		t.Fatal(b)
	}
	if len(got["Frames"].Blocks) != 2 || len(got["BIT"].Blocks) != 2 {
		t.Fatal(got)
	}
	for _, b := range []block{{3, 3, "Free", ""}, {6, 3, "main", "Function"}, {9, 1, "values", "Constant data"}} {
		if !slices.Contains(got["CODE"].Blocks, b) {
			t.Error(got["CODE"])
		}
	}
}

func TestLinkedStorageSizes(t *testing.T) {
	out, err := mcs51.Compile([]byte("[[djnz51::sfr(0x90)]] volatile unsigned int TIMER; volatile unsigned char buf[7]; void main(void){buf[0]=TIMER;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.StorageBytes["buf"] != 7 || m.StorageBytes["TIMER"] != 2 {
		t.Fatal(m.StorageBytes)
	}
	mem := buildMemory(m, nil)
	if m.StackBase != 0 || m.Stack == 0 || mem.Regions[0].Used != m.RAM+m.Stack {
		t.Fatal(mem)
	}
}

func TestMemoryPlacementLabels(t *testing.T) {
	out, err := mcs51.Compile([]byte(`[[djnz51::xdata]] unsigned char buf[4];
 volatile unsigned char result;
 void main(void){ result=buf[2]; }`), false)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, r := range buildMemory(out.Map, nil).Regions {
		for _, b := range r.Blocks {
			kinds[b.Name] = b.Kind
		}
	}
	if kinds["buf"] != "Requires XDATA" || kinds["result"] != "Compiler chose DATA" {
		t.Fatal(kinds)
	}
}

func TestInterruptBankAccounting(t *testing.T) {
	m := mcs51.Map{RAM: 24, Placement: place.Result{DirectEnd: 24}, Interrupts: []mcs51.Interrupt{{Bank: 2, Priority: 1}, {Bank: 1}, {Bank: 1}}}
	for _, r := range buildMemory(m, nil).Regions {
		if r.Name == "DATA" {
			if r.Used != 24 || r.Blocks[1].Name != "Register bank 1" || r.Blocks[2].Name != "Register bank 2" {
				t.Fatal(r)
			}
			return
		}
	}
	t.Fatal("missing DATA")
}

func TestExternalCodeMemory(t *testing.T) {
	out, err := mcs51.Compile([]byte("[[djnz51::code_at(0x600)]] const unsigned serial; void main(){}"), false)
	if err != nil {
		t.Fatal(err)
	}
	r := codeRegion(out.Map, nil)
	r.finish(0)
	if r.Used != 2 || !slices.Contains(r.Blocks, block{0x600, 2, "serial", "External CODE"}) {
		t.Fatal(r)
	}
}

func TestBankByteAccounting(t *testing.T) {
	m := mcs51.Map{RAM: 16, Interrupts: []mcs51.Interrupt{{Bank: 1}}, BankBytes: map[string]int{"ticks": 9},
		Placement:    place.Result{DirectEnd: 16, Locations: map[string]place.Location{"ticks": {Space: place.DATA, Address: 9}}},
		StorageBytes: map[string]int{"ticks": 1}}
	var found bool
	for _, r := range buildMemory(m, nil).Regions {
		if r.Name == "DATA" && r.Used != 16 {
			t.Fatalf("counted register twice: %+v", r)
		}
		if r.Name == "Shared slots" {
			found = slices.Contains(r.Blocks, block{9, 1, "ticks", "Register bank 1 · R1"})
		}
	}
	if !found {
		t.Fatal("missing register alias")
	}
}
