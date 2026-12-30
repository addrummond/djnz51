package mcs51

import "testing"

func TestRegisterTransfers(t *testing.T) {
	var a Asm
	a.Emit("MOVDD", 7, 8)
	a.Emit("MOVDD", 8, 7)
	a.Emit("MOVDI", 0, 12)
	a.Emit("MOVAD", 2)
	a.Emit("MOVDA", 3)
	a.Emit("MOVDD", 8, 9)
	for _, op := range []string{"ADD", "ADDC", "SUBB", "ANL", "ORL", "XRL", "INC", "DEC"} {
		a.Emit(op, 3)
	}
	shortenRegisters(a.nodes)
	image, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xaf, 8, 0x8f, 8, 0x78, 12, 0xea, 0xfb, 0x85, 9, 8, 0x2b, 0x3b, 0x9b, 0x5b, 0x4b, 0x6b, 0x0b, 0x1b}
	if len(image) != len(want) {
		t.Fatal(image)
	}
	for i, b := range want {
		if image[uint32(i)] != b {
			t.Fatalf("byte %d: got %x, want %x", i, image[uint32(i)], b)
		}
	}
}
