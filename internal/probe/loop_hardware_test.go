package probe

import (
	"os"
	"testing"
	"time"
)

// This hand-encoded image keeps the oracle independent of the compiler.
// ANL PCA0MD,#0xbf disables the watchdog. The loop is INC A, INC DPTR,
// NOP, CPL A, SJMP -6. No port or crossbar configuration.
const loopHEX = ":0900000053D9BF04A300F480FAF7\n:00000001FF\n"

func verifiedLoop(t *testing.T, d Device, guard string) Device {
	t.Helper()
	if os.Getenv(guard) != "efm8sb10f8g" {
		t.Skip("requires the dedicated SB10 loop fixture")
	}
	path := t.TempDir() + "/loop.hex"
	if err := os.WriteFile(path, []byte(loopHEX), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Verify(t.Context(), "efm8sb10f8g", path); err != nil {
		t.Fatal(err)
	}
	return d
}

func checkLoop(t *testing.T, d Device) {
	t.Helper()
	ctx := t.Context()
	for i := range 2000 {
		r, err := d.Debug(ctx, DebugOptions{})
		if err != nil || len(r.PCs) != 1 || r.PCs[0] < 3 || r.PCs[0] > 7 {
			t.Fatalf("attach %d: %+v %v", i, r, err)
		}
	}
	t.Log("2000 halt/resume sessions")
	r, err := d.Debug(ctx, DebugOptions{Steps: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.PCs) != 5001 {
		t.Fatal("truncated trace")
	}
	for i, v := range r.PCs {
		if want := 3 + uint16((int(r.PCs[0])-3+i)%5); v != want {
			t.Fatalf("step %d: PC=%x want %x", i, v, want)
		}
	}
	t.Log("5000 checked steps")
	for i := range 100 {
		slots := []uint16{0x100, 0x101, 0x102, 0x103}
		slots[i%4] = uint16(3 + i%5)
		r, err := d.Debug(ctx, DebugOptions{Breakpoints: slots, Timeout: time.Second})
		if err != nil || len(r.PCs) != 1 || r.PCs[0] != slots[i%4] {
			t.Fatalf("comparator %d: %+v %v", i%4, r, err)
		}
	}
	t.Log("100 four-comparator sessions")
}
