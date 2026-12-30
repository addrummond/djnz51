package ihex

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseAndEncode(t *testing.T) {
	input := []byte(":020000040000FA\n:03000000010203F7\n:00000001FF\n")
	got, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	want := Image{0: 1, 1: 2, 2: 3}
	if len(got) != len(want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	for address, value := range want {
		if got[address] != value {
			t.Errorf("address %#x = %#x, want %#x", address, got[address], value)
		}
	}
	encoded, err := got.Encode()
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := Parse(encoded)
	if err != nil {
		t.Fatalf("parse encoded data: %v\n%s", err, encoded)
	}
	if len(roundTrip) != len(got) {
		t.Fatalf("round trip = %#v, want %#v", roundTrip, got)
	}
	for address, value := range got {
		if roundTrip[address] != value {
			t.Errorf("round trip at %#x = %#x, want %#x", address, roundTrip[address], value)
		}
	}
}

func TestParseExtendedAddressForms(t *testing.T) {
	input := formatRecord(0, recordSegment, []byte{0x12, 0x34}) + formatRecord(0x10, recordData, []byte{0xA0}) + formatRecord(0, recordLinear, []byte{0, 1}) + formatRecord(0x20, recordData, []byte{0x5A}) + formatRecord(0, recordEOF, nil)
	image, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if image[0x12350] != 0xA0 || image[0x10020] != 0x5A {
		t.Fatalf("unexpected addresses: %#v", image)
	}
}

func TestEncodeDeterministicBoundaries(t *testing.T) {
	image := Image{0xFFFF: 1, 0x10000: 2, 0x10001: 3, 0x20000: 4, 0x10010: 5}
	first, err := image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := image.Encode()
	if !bytes.Equal(first, second) {
		t.Fatal("encoding is not deterministic")
	}
	parsed, err := Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != len(image) {
		t.Fatalf("got %d bytes, want %d", len(parsed), len(image))
	}
	for address, value := range image {
		if parsed[address] != value {
			t.Errorf("address %#x = %#x, want %#x", address, parsed[address], value)
		}
	}
	if !strings.Contains(string(first), ":020000000203F9") {
		t.Fatalf("expected record beginning at 0x10000, got %s", first)
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]string{
		"malformed":          "garbage\n",
		"invalid hex":        ":GG00000000\n",
		"odd digits":         ":00000001F\n",
		"truncated":          ":0100000001\n",
		"bad checksum":       ":0100000000FE\n:00000001FF\n",
		"duplicate":           ":0100000001FE\n:0100000002FD\n:00000001FF\n",
		"no EOF":             ":0100000001FE\n",
		"data after EOF":     ":00000001FF\n:0100000001FE\n",
		"unsupported record": ":00000003FD\n:00000001FF\n",
		"empty data":         ":00000000FF\n:00000001FF\n",
		"bad EOF":            ":0100000100FE\n",
		"bad segment":        ":0100000200FD\n:00000001FF\n",
		"bad linear":         ":020001040000F9\n:00000001FF\n",
		"overflow":           formatRecord(0, recordLinear, []byte{0xFF, 0xFF}) + formatRecord(0xFFFF, recordData, []byte{0xAA, 0xBB}) + formatRecord(0, recordEOF, nil),
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(input)); err == nil {
				t.Fatalf("Parse(%q) succeeded", input)
			}
		})
	}
}

func TestParseRecordOrderAndWhitespace(t *testing.T) {
	input := "  :0100010002FC  \r\n:0100000001FE\n:00000001FF\n"
	image, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if image[0] != 1 || image[1] != 2 {
		t.Fatalf("unexpected image %#v", image)
	}
}

func TestRanges(t *testing.T) {
	image := Image{5: 1, 3: 2, 4: 3, 9: 4, 0xFFFFFFFF: 5}
	got := image.Ranges()
	want := []Range{{3, 5}, {9, 9}, {0xFFFFFFFF, 0xFFFFFFFF}}
	if len(got) != len(want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("range %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestValidate(t *testing.T) {
	image := Image{0x100: 1, 0x101: 2, 0x200: 3}
	if err := image.Validate([]Range{{0x100, 0x101}, {0x200, 0x200}}); err != nil {
		t.Fatal(err)
	}
	for _, allowed := range [][]Range{
		{{0x100, 0x100}, {0x200, 0x200}},
		{{0x101, 0x100}},
		nil,
	} {
		if err := image.Validate(allowed); err == nil {
			t.Errorf("Validate(%#v) succeeded", allowed)
		}
	}
}
