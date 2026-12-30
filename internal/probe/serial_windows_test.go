package probe

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestCOMPath(t *testing.T) {
	for in, want := range map[string]string{
		"COM4": `\\.\COM4`, "com12": `\\.\COM12`, `\\.\COM125`: `\\.\COM125`,
	} {
		if got, err := comPath(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "COM", "COM0", "COM-1", "COM1:", "COM2.txt", `\\.\PhysicalDrive0`, "COM1\x00"} {
		if _, err := comPath(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func TestPicoWindowsDeadline(t *testing.T) {
	d := benchPico(t)
	p, err := d.openPico()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if other, err := d.OpenConsole(115200); err == nil {
		other.Close()
		t.Fatal("second open of claimed port succeeded")
	}
	if err := p.SetDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("idle read: got %v, want deadline exceeded", err)
	}
	// A cancelled read must leave the next request usable.
	counters(t, p)
}
