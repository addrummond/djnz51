package mcs51

import (
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/target"
)

func compileSerialSource(t *testing.T, source string) (Output, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "serial.c")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	device, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	return CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: device})
}

func TestSerialDivisors(t *testing.T) {
	type request struct {
		clock, rate, ppm uint64
		uart             bool
	}
	cases := []request{
		{0, 1, 0, false}, {25000001, 1000, 5000, false},
		{24500000, 0, 0, true}, {24500000, 1, 1000000, true},
		{24500000, 12250001, 1000000, true}, {24500000, 12250000, 0, true},
		{12288, 1, 0, false}, {12289, 1, 1000000, false},
		{256, 1, 0, false}, {25, 1, 1000001, false},
		{24_000_000, 10_000_000, 200000, false}, // Equal frequency errors at /2 and /3.
		{20_000_000, 14_000_000, 300000, false}, // Nearest period and frequency differ.
		{24_500_000, 115200, 3177, true},        // Just below and above the exact error.
		{24_500_000, 115200, 3178, true},
		{24_500_000, 4000, 5000, false},
	}
	rng := rand.New(rand.NewSource(51))
	for i := 0; i < 40; i++ {
		clock := uint64(rng.Intn(25_000_000) + 1)
		rate := (clock / uint64(rng.Intn(25000)+1)) + 1
		cases = append(cases, request{clock, rate, uint64(rng.Intn(10_000)), i%2 == 0})
	}

	// Enumerate every hardware divisor with host arithmetic. The C
	// implementation needs to consider only the neighbors of the ideal.
	oracle := func(r request) uint16 {
		rate := r.rate
		if r.uart {
			rate *= 2
		}
		if r.clock == 0 || r.clock > 25000000 || rate == 0 || rate > r.clock ||
			rate*12288 < r.clock || r.ppm > 1000000 {
			return 0
		}
		var plan uint16
		var bestDivisor, bestError uint64
		for _, s := range []struct{ prescale, ckcon uint64 }{{1, 8}, {4, 1}, {12, 0}, {48, 2}} {
			for ticks := uint64(1); ticks <= 256; ticks++ {
				divisor := s.prescale * ticks
				delta := int64(r.clock) - int64(rate*divisor)
				if delta < 0 {
					delta = -delta
				}
				error := uint64(delta)
				if plan == 0 || error*bestDivisor < bestError*divisor {
					plan = uint16(0x8000 | s.ckcon<<8 | (256 - ticks))
					bestDivisor, bestError = divisor, error
				}
			}
		}
		if bestError*1000000 > rate*bestDivisor*r.ppm {
			return 0
		}
		return plan
	}

	var source strings.Builder
	source.WriteString("#include <board/serial.h>\nvoid main(void) {\n")
	for _, r := range cases {
		fn := "timer1_plan"
		if r.uart {
			fn = "uart0_plan"
		}
		fmt.Fprintf(&source, "__djnz51_consteval_assert(%s(%dUL, %dUL, %dUL) == %dU);\n",
			fn, r.clock, r.rate, r.ppm, oracle(r))
	}
	source.WriteString("}\n")
	out, err := compileSerialSource(t, source.String())
	if err != nil {
		t.Fatalf("%v\n%s", err, source.String())
	}
	empty, err := compileSerialSource(t, "void main(void) {}")
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(out.Image, empty.Image) || out.Map.RAM != empty.Map.RAM ||
		out.Map.Stack != empty.Map.Stack {
		t.Fatal(out.Listing)
	}
}

func TestSerialRequirementDiagnostics(t *testing.T) {
	for _, tt := range []struct{ rate, ppm, reason string }{
		{"0", "5000", "assertion failed"},
		{"115200", "3177", "assertion failed"},
		{"baud", "5000", "runtime argument to"},
	} {
		t.Run(tt.rate+"-"+tt.ppm, func(t *testing.T) {
			source := fmt.Sprintf(`#include <board/serial.h>
volatile uint32_t baud;
void main(void) {
    uint16_t plan = uart0_plan(24500000UL, %s, %s);
    __djnz51_consteval_assert(plan != 0);
}
`, tt.rate, tt.ppm)
			_, err := compileSerialSource(t, source)
			if err == nil || !strings.Contains(err.Error(), "compile-time assertion") ||
				!strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("wanted %q, got %v", tt.reason, err)
			}
		})
	}
}

func TestSerialExamples(t *testing.T) {
	device, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"timer", "uart"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "benchmarks", "serial", name+".c")
			opts := Options{Target: device}
			direct, err := CompileFilesWithOptions([]string{path}, nil, []string{"SERIAL_DIRECT=1"}, opts)
			if err != nil {
				t.Fatal(err)
			}
			out, err := CompileFilesWithOptions([]string{path}, nil, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(out.Image, direct.Image) || out.Map.RAM != 8 || out.Map.Stack != 0 ||
				!maps.Equal(out.Map.Frames, direct.Map.Frames) {
				t.Fatalf("configuration differs from direct C\n%s\n%s", out.Listing, direct.Listing)
			}

			// The CPU models register storage. The harness supplies oscillator
			// readiness and stops when Timer 1 starts (timer) or TX begins (UART).
			for _, initial := range []byte{0x37, 0x75} {
				cpu := &emu.CPU{Target: device}
				for addr, value := range out.Image {
					cpu.Code[addr] = value
				}
				cpu.Reset()
				cpu.SetDirect(0x88, 0xc1) // Timer 1 running, TF1 and IT0 set.
				cpu.SetDirect(0x89, initial&0x0f|0x10)
				cpu.SetDirect(0x8e, initial)

				type write struct{ addr, value byte }
				want := []write{{0x88, 0x81}, {0x89, initial&0x0f | 0x20},
					{0x8e, initial&^0x0b | 2}, {0x8d, 0x80}, {0x8b, 0x80},
					{0x88, 0x01}, {0x88, 0x41}}
				if name == "uart" {
					want[2].value = initial | 8
					want[3].value = 0x96
					want[4].value = 0x96
					want = append(want, write{0x98, 0x50}, write{0x99, 0x55})
				}
				addresses := []byte{0x88, 0x89, 0x8e, 0x8d, 0x8b, 0x98, 0x99}
				var got []write
				for steps := 0; steps < 200 && len(got) < len(want); steps++ {
					before := make([]byte, len(addresses))
					for i, addr := range addresses {
						before[i] = cpu.Direct(addr)
					}
					if err := cpu.Step(); err != nil {
						t.Fatal(err)
					}
					if cpu.Direct(0xb2)&0x80 != 0 {
						cpu.SetDirect(0xb2, cpu.Direct(0xb2)|0x40)
					}
					if cpu.Direct(0xa9) == 0 {
						cpu.SetDirect(0xa9, 0x80)
					}
					for i, addr := range addresses {
						if value := cpu.Direct(addr); value != before[i] {
							got = append(got, write{addr, value})
						}
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("initial CKCON0 %#02x: writes %02x, want %02x", initial, got, want)
				}
			}
		})
	}
}
