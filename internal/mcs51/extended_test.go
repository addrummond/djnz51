package mcs51

import "testing"

func TestCodeAddressAndShiftEncodings(t *testing.T) {
	var a Asm
	a.Org(0x12f8)
	a.Jump("MOVDPTR", "table")
	a.Emit("MOVC")
	a.Emit("ANLI", 15)
	a.Emit("RLC")
	a.Emit("MOVCBIT", 0xe7)
	a.Emit("RRC")
	a.Label("table")
	a.Emit("DB", 0xcd)
	image, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x90, 0x13, 0x02, 0x93, 0x54, 15, 0x33, 0xa2, 0xe7, 0x13, 0xcd}
	for i, v := range want {
		if image[0x12f8+uint32(i)] != v {
			t.Fatalf("byte %d: got %x, want %x", i, image[0x12f8+uint32(i)], v)
		}
	}
}
