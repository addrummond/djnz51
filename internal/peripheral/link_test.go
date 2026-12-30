package peripheral_test

import (
	"testing"

	"github.com/addrummond/djnz51/internal/debug51"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/peripheral"
	"github.com/addrummond/djnz51/internal/target"
	"github.com/addrummond/djnz51/sim"
)

// Run the same timer program through the directly linked Go models and
// the two independently compiled WASM modules. Timer 2 reloads every
// 256 SYSCLKs while the foreground polls the low byte.
func TestLinkedTimer(t *testing.T) {
	for _, test := range []struct {
		name string
		lo   byte
	}{{"efm8sb1", 0xcc}, {"efm8bb3", 0xce}} {
		t.Run(test.name, func(t *testing.T) {
			m := new(debug51.Machine)
			m.CPU.Target, _ = target.Parse(test.name)
			m.Reset()
			code := []byte{
				0x75, 0x8e, 16, 0x75, 0xca, 0, 0x75, 0xcb, 255,
				0x75, test.lo, 0, 0x75, test.lo + 1, 255,
				0x75, 0xc8, 4, 0x75, 0xa8, 0xa0,
				0xe5, test.lo, 0x80, 0xfc,
			}
			image := ihex.Image{0x2b: 0xc2, 0x2c: 0xcf, 0x2d: 0x32} // CLR TF2H / RETI
			for i, b := range code {
				image[uint32(i)] = b
			}
			for a, b := range image {
				m.Loaded[a] = true
				m.CPU.Code[a] = b
			}
			hex, err := image.Encode()
			if err != nil {
				t.Fatal(err)
			}
			direct, err := sim.New(test.name, hex, sim.Pins{})
			if err != nil {
				t.Fatal(err)
			}
			const steps = 10000
			for range steps {
				if err := direct.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = peripheral.Run(m, peripheral.Default(m.CPU.Target), peripheral.Console{}, nil, steps); err != nil {
				t.Fatal(err)
			}
			if m.Interrupts < 50 || direct.Interrupts[5] != m.Interrupts || m.Instructions != direct.Instructions || m.CPU.Cycles != direct.Ticks() || m.CPU.PC != direct.PC() {
				t.Fatalf("WASM pc=%x cycles=%d irqs=%d, Go pc=%x cycles=%d irqs=%d", m.CPU.PC, m.CPU.Cycles, m.Interrupts, direct.PC(), direct.Ticks(), direct.Interrupts[5])
			}
		})
	}
}

func TestPluginValidation(t *testing.T) {
	for _, code := range [][]byte{[]byte("not wasm"), []byte("\x00asm\x01\x00\x00\x00")} {
		if err := peripheral.Validate(code); err == nil {
			t.Fatal("invalid peripheral accepted")
		}
	}
}

// Include module initialization and profile transfer in each timed run.
func BenchmarkLinkedRun(b *testing.B) {
	for _, tc := range []struct {
		name string
		code []byte
	}{
		{"Loop", []byte{0x80, 0xfe}},
		{"TimerRead", []byte{0x75, 0x89, 32, 0x75, 0x88, 64, 0xe5, 0x8b, 0x80, 0xfc}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := new(debug51.Machine)
			m.CPU.Target, _ = target.Parse("efm8sb1")
			copy(m.CPU.Code[:], tc.code)
			for i := range tc.code {
				m.Loaded[i] = true
			}
			for b.Loop() {
				m.Reset()
				if _, err := peripheral.Run(m, peripheral.Default(m.CPU.Target), peripheral.Console{}, nil, 5000000); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
