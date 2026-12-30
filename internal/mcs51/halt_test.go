package mcs51

import "testing"

func TestHaltIntrinsic(t *testing.T) {
	if _, err := Compile([]byte("void main(void){__halt(1);}"), false); err == nil {
		t.Fatal("accepted argument to __halt")
	}
	out, err := Compile([]byte("void main(void){__halt();}"), false)
	if err != nil {
		t.Fatal(err)
	}
	pcs := HaltPCs(out.Map.Code)
	pc := uint32(out.Map.Code["main"])
	if len(pcs) != 1 || uint32(pcs[0]) != pc || out.Image[pc] != 0x80 || out.Image[pc+1] != 0xfe || out.Map.MainReturns {
		t.Fatal(pcs, out.Listing)
	}
}
