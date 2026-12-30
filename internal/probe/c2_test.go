package probe

import (
	"bytes"
	"strings"
	"testing"
)

func identify(b *packets, selectC2 bool) (id Identification, err error) {
	err = withC2(b, selectC2, func(_ c2Port, v Identification) error { id = v; return nil })
	return
}

func TestC2Identification(t *testing.T) {
	p := &packets{replies: [][]byte{
		{0x42, 0, 0, 0}, {0xe5, 0x0c, 0, 0, 0, 0, 0, 0}, {6, 0, 0, 0},
		{0, 0, 0, 0}, {0x25, 0, 0, 0, 0},
		{0, 0, 0, 0}, {2, 0, 0, 0, 0},
	}}
	id, err := identify(p, false)
	if err != nil || id != (Identification{0x25, 2, 3301}) || id.Family() != "EFM8SB1" {
		t.Fatal(id, err)
	}
	want := []byte{0xc7, 0xff, 7, 0xc7, 0xfe, 0x17, 3, 1, 0, 0, 0, 0x17, 0, 0, 1, 0, 0x17, 3, 1, 0, 0, 1, 0x17, 0, 0, 1, 0}
	if !bytes.Equal(p.Bytes(), want) {
		t.Fatalf("unexpected C2 traffic %x", p.Bytes())
	}
}

func TestC2Failure(t *testing.T) {
	mask := []byte{0x42, 0, 0, 0}
	v := []byte{0xe5, 0x0c, 0, 0, 0, 0, 0, 0}
	c2 := []byte{6, 0, 0, 0}
	swd := []byte{1, 0, 0, 0}
	ok := []byte{0, 0, 0, 0}
	fail := []byte{255, 255, 255, 255}
	for _, tc := range []struct {
		name    string
		replies [][]byte
		change  bool
		msg     string
		suffix  []byte
	}{
		{"no C2", [][]byte{{2, 0, 0, 0}}, false, "does not advertise", []byte{0xc7, 0xff}},
		{"unpowered", [][]byte{mask, make([]byte, 8)}, false, "0 mV", []byte{7}},
		{"unset", [][]byte{mask, v, ok}, false, "-select-c2", []byte{0xc7, 0xfe}},
		{"select from unset", [][]byte{mask, v, ok, ok, c2, fail}, true, "status -1", []byte{0x17, 3, 1, 0, 0, 0}},
		{"preserve SWD", [][]byte{mask, v, swd}, false, "-select-c2", []byte{0xc7, 0xfe}},
		{"short response", [][]byte{mask, v, c2, ok, {0x25}}, false, "unexpected EOF", []byte{0x17, 0, 0, 1, 0}},
		{"address failure", [][]byte{mask, v, c2, fail}, false, "status -1", []byte{0x17, 3, 1, 0, 0, 0}},
		{"read failure", [][]byte{mask, v, c2, ok, {1, 0, 0, 0, 128}}, false, "status -2147483648", []byte{0x17, 0, 0, 1, 0}},
		{"floating bus", [][]byte{mask, v, c2, ok, {255, 0, 0, 0, 0}}, false, "invalid C2", []byte{0x17, 0, 0, 1, 0}},
		{"restore on failure", [][]byte{mask, v, swd, swd, c2, fail, c2, swd}, true, "status -1", []byte{0xc7, 1, 0xc7, 0xfe}},
		{"restore failed", [][]byte{mask, v, swd, swd, c2, ok, {0x25, 0, 0, 0, 0}, ok, {2, 0, 0, 0, 0}, c2, c2}, true, "restore interface", []byte{0xc7, 1, 0xc7, 0xfe}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &packets{replies: tc.replies}
			_, err := identify(p, tc.change)
			if err == nil || !strings.Contains(err.Error(), tc.msg) || len(p.replies) != 0 || !bytes.HasSuffix(p.Bytes(), tc.suffix) {
				t.Fatalf("writes %x, remaining %d, error %v", p.Bytes(), len(p.replies), err)
			}
		})
	}
}
