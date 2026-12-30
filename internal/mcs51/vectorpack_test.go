package mcs51

import (
	"strings"
	"testing"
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
