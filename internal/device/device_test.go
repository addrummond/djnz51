package device_test

import (
	"math/bits"
	"testing"

	"github.com/addrummond/djnz51/internal/device"
	"github.com/addrummond/djnz51/internal/target"
)

func TestDeviceTables(t *testing.T) {
	names := map[string]bool{}
	slots := map[[2]byte]string{}
	direct, rtc := 0, 0
	for _, r := range device.Registers {
		if names[r.Name] || len(r.Fields) == 0 || r.Reset&^r.Known != 0 {
			t.Fatal(r)
		}
		names[r.Name] = true
		var pages []byte
		switch r.Page {
		case "all":
			pages = []byte{0, 15}
		case "00":
			pages = []byte{0}
		case "0F":
			pages = []byte{15}
		case "rtc":
			pages = []byte{16}
		default:
			t.Fatal(r)
		}
		if r.Page == "rtc" {
			rtc++
		} else {
			direct++
			if r.Address < 128 {
				t.Fatal(r)
			}
		}
		for _, page := range pages {
			key := [2]byte{page, r.Address}
			if other := slots[key]; other != "" {
				t.Fatal(other, r.Name)
			}
			slots[key] = r.Name
		}
		checkFields(t, r)
	}
	if direct != 136 || rtc != 11 {
		t.Fatalf("%d direct and %d RTC registers", direct, rtc)
	}
	dev, _ := target.Parse("efm8sb1")
	vectors := map[int]bool{}
	for _, v := range device.Vectors {
		if vectors[v.Number] || !dev.SupportsVector(v.Number) {
			t.Fatal(v)
		}
		vectors[v.Number] = true
	}
	for i := 0; i < 22; i++ {
		if vectors[i] != (i != 13 && i != 18) {
			t.Fatal(i)
		}
	}
}

func checkFields(t *testing.T, r device.Register) {
	t.Helper()
	var used byte
	for _, f := range r.Fields {
		width := int(f.Mask) >> f.Shift()
		if width == 0 || width&(width+1) != 0 || used&f.Mask != 0 || f.Access != "R" && f.Access != "W" && f.Access != "RW" {
			t.Fatal(r.Name, f)
		}
		used |= f.Mask
		labels := map[string]bool{}
		codes := map[int]bool{}
		for _, v := range f.Values {
			if v.Code < 0 || v.Code > width || labels[v.Name] || codes[v.Code] {
				t.Fatal(r.Name, f.Name, v)
			}
			labels[v.Name] = true
			codes[v.Code] = true
		}
	}
}

func TestBB3Fields(t *testing.T) {
	dev, _ := target.Parse("efm8bb3")
	names := map[string]bool{}
	fields, addressable := 0, 0
	for _, r := range dev.Registers() {
		if len(r.Fields) == 0 || r.Reset&^r.Known != 0 {
			t.Fatal(r)
		}
		checkFields(t, r)
		if names[r.Name] {
			continue
		}
		names[r.Name] = true
		fields += len(r.Fields)
		if r.Address%8 == 0 {
			for _, f := range r.Fields {
				addressable += bits.OnesCount8(f.Mask)
			}
		}
	}
	if len(names) != 231 || fields != 812 || addressable != 174 {
		t.Fatalf("got %d SFRs, %d fields, %d addressable bits", len(names), fields, addressable)
	}
}
