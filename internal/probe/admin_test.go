package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPowerCommands(t *testing.T) {
	const query = "target power\r\n"
	const on = "Target power is on\r\nTB> "
	const off = "Target power is off\r\nTB> "
	const disable = "Target power off\r\nTB> "
	const enable = "Target power on\r\nTB> "
	for _, tc := range []struct {
		name, action, reply, want string
		fail                      bool
	}{
		{"query", "", on, query, false},
		{"unchanged", "on", on, query, false},
		{"switch off", "off", on + disable + off, query + "target power off\r\n" + query, false},
		{"cycle", "cycle", on + disable + off + enable + on, query + "target power off\r\n" + query + "target power on\r\n" + query, false},
		{"no supply", "cycle", off, query, true},
		{"unknown", "on", "unknown\r\nTB> ", query, true},
		{"rejected", "on", off + "[ERROR6]: failed\r\nTB> ", query + "target power on\r\n", true},
		{"still off", "on", off + enable + off, query + "target power on\r\n" + query, true},
		{"failed off", "cycle", on + disable + on, query + "target power off\r\n" + query, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &exchange{Reader: strings.NewReader("TB> " + tc.reply)}
			a, err := startAdmin(e)
			if err != nil {
				t.Fatal(err)
			}
			var waited time.Duration
			_, err = a.power(tc.action, func(d time.Duration) { waited += d })
			if (err != nil) != tc.fail || e.sent.String() != tc.want {
				t.Fatalf("commands %q, error %v", e.sent.String(), err)
			}
			if (waited == time.Second) != (tc.name == "cycle") {
				t.Fatal(waited)
			}
		})
	}
}

func TestTunnel(t *testing.T) {
	// USBT status, unrelated control record, then prompt split across frames.
	response := append([]byte{0x7a, 0xda, 0x87, 5}, make([]byte, 20)...)
	response = append(response, 0x2a, 0xda, 0x2a, 0xda, 9, 0x40, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	for _, s := range []string{"TB", "> "} {
		response = append(response, 0x2a, 0xda, 0x2a, 0xda, 1, 0x20, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		response = append(response, s...)
	}
	size := binary.LittleEndian.AppendUint32(nil, uint32(len(response)))
	for _, replies := range [][][]byte{{size, response}, {append(size, response...)}} {
		p := &packets{replies: append(replies, []byte{30, 0, 0, 0})}
		u := &tunnel{usb: p}
		if _, err := startAdmin(u); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(u, "target power\r\n"); err != nil {
			t.Fatal(err)
		}
		want := []byte{0xee, 0, 3, 0, 1, 0, 0, 128, 0, 0, 0xee, 1, 3, 0, 1, 0, 30, 0, 0, 0, 0x2a, 0xda, 0x2a, 0xda, 1, 0x20, 14, 0, 0, 0, 0, 0, 0, 0, 0, 0}
		if !bytes.Equal(p.Bytes(), append(want, "target power\r\n"...)) {
			t.Fatalf("unexpected wire data %x", p.Bytes())
		}
	}
	for _, bad := range [][]byte{nil, make([]byte, 24), response[:25], response[:len(response)-1]} {
		if err := new(tunnel).decode(bad); err == nil {
			t.Fatal("accepted malformed frame")
		}
	}
}

func TestVCOMNoChange(t *testing.T) {
	e := &exchange{Reader: strings.NewReader("TB> Active port speed : 115200\r\nTB> ")}
	a, err := startAdmin(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.vcom(115200); err != nil || e.sent.String() != "serial vcom\r\n" {
		t.Fatal(err, e.sent.String())
	}
}

func TestStarterKitTunnel(t *testing.T) {
	for _, tc := range []struct {
		status         uint32
		open, fallback bool
	}{
		{0x80000001, true, true}, {0x80000002, true, false}, {0x80000001, false, false},
	} {
		p := &packets{replies: [][]byte{binary.LittleEndian.AppendUint32(nil, tc.status)}}
		err := (&tunnel{usb: p}).channel(tc.open)
		if err == nil || (err == ErrNoAdminTunnel) != tc.fallback {
			t.Fatal(tc, err)
		}
	}
}
