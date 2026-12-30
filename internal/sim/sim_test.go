package sim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func TestProtocolValidation(t *testing.T) {
	path := fixtureFile(t, nil)
	if _, err := validate(path, smokeMailbox, []Command{{Sample, 0}, {Reset, 0}, {Finish, 0}}); err != nil {
		t.Fatal(err)
	}
	for _, commands := range [][]Command{
		nil,
		{{Sample, 0}},
		{{Finish, 0}, {Sample, 0}, {Finish, 0}},
		{{0, 0}, {Finish, 0}},
	} {
		if _, err := validate(path, smokeMailbox, commands); err == nil {
			t.Errorf("accepted invalid commands %v", commands)
		}
	}
	for _, mailbox := range []Mailbox{
		{9, 0x20, 0x80, 0x21, 0x22},
		{9, 0x20, 0x20, 0x20, 0x22},
		{9, 9, 0x20, 0x21, 0x22},
		{9, 0x23, 0x20, 0x21, 0x22},
	} {
		if _, err := validate(path, mailbox, []Command{{Finish, 0}}); err == nil {
			t.Errorf("accepted invalid mailbox %+v", mailbox)
		}
	}
}

func TestLiveSmoke(t *testing.T) {
	if err := Smoke(); err != nil {
		t.Fatal(err)
	}
}

func TestLiveResponseFallthrough(t *testing.T) {
	// The response store at 0x000a falls through to the ready point.
	program := []byte{
		0x02, 0x00, 0x03, // LJMP 0x0003
		0x75, 0x81, 0x2f, // MOV SP,#0x2f
		0x80, 0x04, // SJMP 0x000c
		0xe5, 0x21, // MOV A,0x21
		0xf5, 0x22, // MOV 0x22,A
		0xe5, 0x20, // MOV A,0x20
		0xb4, 0x03, 0xf7, // CJNE A,#3,0x0008
		0x80, 0xfe, // SJMP 0x0011
	}
	patch := make(map[uint32]byte)
	for i, value := range program {
		patch[uint32(i)] = value
	}
	mailbox := smokeMailbox
	mailbox.Ready, mailbox.Done = 0x0c, 0x11
	got, err := Run(fixtureFile(t, patch), mailbox, []Command{{Sample, 0xa5}, {Finish, 0}})
	if err != nil || len(got) != 1 || got[0] != 0xa5 {
		t.Fatalf("response fallthrough produced %x, %v", got, err)
	}
}

func TestRepeatedIndirectResponse(t *testing.T) {
	// MOV R0,#0x22 / MOV @R0,#0xad / NOP / NOP. The response byte
	// starts at 0xad, so neither store changes its value.
	path := fixtureFile(t, map[uint32]byte{0x18: 0x78, 0x19: 0x22, 0x1a: 0x76, 0x1b: 0xad, 0x1c: 0, 0x1d: 0})
	got, err := Run(path, smokeMailbox, []Command{{Sample, 1}, {Sample, 2}, {Finish, 0}})
	if err != nil || string(got) != "\xad\xad" {
		t.Fatalf("got %x: %v", got, err)
	}
}

func TestLiveFailures(t *testing.T) {
	for _, test := range []struct {
		name string
		edit map[uint32]byte
		want string
	}{
		{"missing response", map[uint32]byte{0x1c: 0, 0x1d: 0}, "expected response write"},
		{"duplicate response", map[uint32]byte{0x1a: 0xf5, 0x1b: 0x22}, "expected breakpoint at 0x0009"},
		{"early completion", map[uint32]byte{0x1f: 0}, "expected breakpoint at 0x0009"},
		{"endless loop", map[uint32]byte{0x1f: 0xfe}, "timed out"},
	} {
		t.Run(test.name, func(t *testing.T) {
			commands := []Command{{Sample, 0x37}, {Finish, 0}}
			path := fixtureFile(t, test.edit)
			_, err := Run(path, smokeMailbox, commands)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "Go simulator") {
				t.Fatalf("got %v, expected %q", err, test.want)
			}
		})
	}
}

func fixtureFile(t *testing.T, patch map[uint32]byte) string {
	t.Helper()
	image, err := ihex.Parse(SmokeImage())
	if err != nil {
		t.Fatal(err)
	}
	for address, value := range patch {
		image[address] = value
	}
	data, err := image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "smoke.hex")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
