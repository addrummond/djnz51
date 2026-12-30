package probe

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func TestProbeUSBID(t *testing.T) {
	for _, id := range []string{"0105", "1024"} {
		if !probeUSBID("1366", id, 16) {
			t.Fatal(id)
		}
	}
	if !probeUSBID("4966", "4132", 10) || probeUSBID("4966", "1024", 10) || probeUSBID("1365", "1024", 16) {
		t.Fatal("unexpected USB match")
	}
}

func TestRegistryBehindHub(t *testing.T) {
	const fixture = `+-o Hub <class IOUSBHostDevice, id 1>
  | +-o J-Link OB <class IOUSBHostDevice, id 2>
  | | "USB Vendor Name" = "Silicon Labs"
  | | "idVendor" = 4966
  | | "idProduct" = 261
  | | "USB Serial Number" = "123"
  | | +-o IOSerialBSDClient
  | |   "IOCalloutDevice" = "/dev/cu.probe"
  | +-o Other <class IOUSBHostDevice, id 3>
  |   +-o IOSerialBSDClient
  |     "IOCalloutDevice" = "/dev/cu.other"
`
	got := parseRegistry([]byte(fixture))
	if len(got) != 1 || got[0] != (Device{Serial: "123", Port: "/dev/cu.probe"}) {
		t.Fatal(got)
	}
}

func TestRegistry(t *testing.T) {
	const fixture = `+-o hub
 | "idVendor" = 42
 +-o child
   "idVendor" = 4966
   "idProduct" = 261
   "USB Vendor Name" = "Silicon Labs"
+-o J-Link OB
 | "USB Vendor Name" = "Silicon Labs"
 | "idVendor" = 4966
 | "idProduct" = 261
 | "USB Serial Number" = "000123"
 +-o interface
 | "USB Serial Number" = "wrong"
 |   +-o IOSerialBSDClient
 |     "IOCalloutDevice" = "/dev/cu.usbmodem1231"
+-o modem
 "IOCalloutDevice" = "/dev/cu.unrelated"
`
	got := parseRegistry([]byte(fixture))
	if len(got) != 1 || got[0] != (Device{Serial: "000123", Port: "/dev/cu.usbmodem1231"}) {
		t.Fatal(got)
	}
	more := append(got, Device{Serial: "456"})
	if _, err := Select(more, ""); err == nil {
		t.Fatal("selected ambiguous probe")
	}
	if d, err := Select(more, "000123"); err != nil || d != got[0] {
		t.Fatal(d, err)
	}
	for _, sn := range []string{"", "0", "42x"} {
		if _, err := Select([]Device{{Serial: sn}}, ""); err == nil {
			t.Fatal(sn)
		}
	}
}

func TestSysfs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux sysfs interface names contain colons, which Windows cannot create")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "1-1")
	if err := os.MkdirAll(filepath.Join(dir, "1-1:1.0", "tty", "ttyACM3"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{"manufacturer": "Silicon Labs", "idVendor": "1366", "idProduct": "0105", "serial": "000123"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, v := range map[string]string{
		"busnum": "2", "devnum": "13", "1-1:1.0/bInterfaceClass": "02",
		"1-1:1.2/bInterfaceClass": "ff", "1-1:1.2/bInterfaceNumber": "02",
		"1-1:1.2/ep_82/type": "Bulk", "1-1:1.2/ep_82/bEndpointAddress": "82",
		"1-1:1.2/ep_03/type": "Bulk", "1-1:1.2/ep_03/bEndpointAddress": "03",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(v+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ep, err := findEndpoints(root, "000123")
	if err != nil || ep != (endpoints{"/dev/bus/usb/002/013", 2, 0x82, 3}) {
		t.Fatal(ep, err)
	}
	got, err := linuxDevices(root)
	if err != nil || len(got) != 1 || got[0] != (Device{Serial: "000123", Port: "/dev/ttyACM3"}) {
		t.Fatal(got, err)
	}
}

type exchange struct {
	*strings.Reader
	sent bytes.Buffer
}

func (e *exchange) Write(data []byte) (int, error) { return e.sent.Write(data) }

func TestVCOM(t *testing.T) {
	const status = "Stored port speed : 11962\r\nActive port speed : 11962\r\nTB> "
	for _, rate := range []int{0, 115200} {
		e := &exchange{Reader: strings.NewReader(status + "OK\r\nTB> Active port speed : 115200\r\nTB> ")}
		got, err := (&admin{bufio.NewReader(e), e}).vcom(rate)
		want := "serial vcom\r\n"
		if rate != 0 {
			want += "serial vcom config --nostore speed 115200\r\nserial vcom\r\n"
		}
		if err != nil || got == "" || e.sent.String() != want {
			t.Fatal(got, err, e.sent.String())
		}
	}
	e := &exchange{Reader: strings.NewReader(status + "error\r\nTB> " + status)}
	if _, err := (&admin{bufio.NewReader(e), e}).vcom(115200); err == nil {
		t.Fatal("ignored failed update")
	}
}

func TestFlashImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in.hex")
	for _, tc := range []struct {
		part  string
		image ihex.Image
		ok    bool
	}{
		{"efm8sb10f8g", ihex.Image{0: 2, 8190: 1}, true},
		{"efm8sb10f8g", ihex.Image{8191: 0}, false},
		{"efm8sb10f8g", ihex.Image{}, false},
		{"efm8sb1", ihex.Image{0: 1}, false},
		{"classic", ihex.Image{0: 1}, false},
	} {
		b, err := tc.image.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = LoadImage(tc.part, path); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

type packets struct {
	bytes.Buffer
	replies [][]byte
}

func (p *packets) Read(dst []byte) (int, error) {
	if len(p.replies) == 0 {
		return 0, io.EOF
	}
	n := copy(dst, p.replies[0])
	p.replies = p.replies[1:]
	return n, nil
}

func TestProbeInfo(t *testing.T) {
	for _, chunks := range [][][]byte{
		{{6, 0, 'O', 'B', 0, 'S', 'i', 0}},
		{{6, 0}, {'O', 'B', 0, 'S', 'i', 0}},
	} {
		p := &packets{replies: append(chunks, []byte{0xe5, 0x0c, 0, 0, 0, 0, 0, 0})}
		got, err := readInfo(p)
		if err != nil || got != (Info{"OB", 3301}) || p.String() != "\x01\x07" {
			t.Fatal(got, err, p.Bytes())
		}
	}
	for _, bad := range [][]byte{{1}, {255, 255}, {0, 0}, {1, 0, 1, 2}, {4, 0, 1}} {
		p := &packets{replies: [][]byte{bad}}
		if _, err := readInfo(p); err == nil || p.String() != "\x01" {
			t.Fatal(bad, err, p.Bytes())
		}
	}
}
