package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestVectorGapTables(t *testing.T) {
	// A five-byte and a three-byte table fill the eight bytes before
	// vector 1. Greedily taking the six-byte table leaves two unused.
	p := irqProgram(t, `
 const unsigned char large[]={1,2,3,4,5,6};
 const unsigned char first[]={7,8,9,10,11};
 const unsigned char second[]={12,13,14};
 unsigned char index,result;
 void tick(){}
 void main(){result=large[index]+first[index]+second[index];}
 `, map[int]string{1: "tick"})
	for _, trial := range []bool{false, true} {
		out, err := compileProgram(p, trial)
		if err != nil {
			t.Fatal(err)
		}
		code := out.Map.Code
		start := 14
		if trial {
			start = 0x800
		}
		if code["@start"] != start || out.Image[0] != 2 || out.Image[11] != 2 {
			t.Fatal(code)
		}
		for _, table := range p.Tables {
			addr := code[table.Name]
			if (addr < start) != (!trial && len(table.Data) != 6) {
				t.Fatal(code)
			}
			for i, b := range table.Data {
				if out.Image[uint32(addr+i)] != b {
					t.Fatal(code, table)
				}
			}
		}
		if len(p.Tables) != 3 || strings.Count(out.Listing, "DB [") != 14 {
			t.Fatal(out.Listing)
		}
	}
}

func TestTableFixupKeepsOtherBytes(t *testing.T) {
	a := Asm{tableStarts: make(map[string]int)}
	a.table(ir.Table{Name: "ptr", Data: []byte{0, 0, 0}})
	a.fixTablePointers([]ir.AddressInit{{Destination: "ptr", Base: "data"}}, Map{Locations: map[string]place.Location{"data": {Space: place.DATA, Address: 42}}})
	img, _, _, err := a.Build()
	if err != nil || len(img) != 3 || img[0] != 42 || img[1] != internalPage || img[2] != 0 {
		t.Fatalf("table bytes %v, error %v", img, err)
	}
}
