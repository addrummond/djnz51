package mcs51

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestDeviceHeader(t *testing.T) {
	dir := t.TempDir()
	compile := func(name, src string) (Output, error) {
		dev, err := target.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "ports.c")
		if err := os.WriteFile(file, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return CompileFilesWithOptions([]string{file}, nil, nil, Options{Target: dev})
	}
	const program = `#include <device.h>
#include <efm8sb1.h>
_Static_assert(CLKSEL_CLKDIV__SHIFT == 4 && CLKSEL_CLKDIV__FMASK == 0x70, "clock");
_Static_assert(P1MDOUT_B2__PUSH_PULL == 4 && P0DRV_PAGE == 15, "ports");
_Static_assert(RTC0CN0_ADDR == 4 && CS0_SCAN_VECTOR == 21, "vectors");
[[djnz51::interrupt(TIMER1_VECTOR)]] void timer(void) { P1_2 = true; }
void main(void){ P1MDOUT |= P1MDOUT_B2__PUSH_PULL; IE_ET1 = 1; }`
	for _, name := range []string{"efm8sb10f8g", "efm8sb10f8a", "efm8sb10f4g", "efm8sb10f2g"} {
		out, err := compile(name, program)
		if err != nil {
			t.Fatal(err)
		}
		if out.Image[0x1b] != 2 || out.Map.Locations["P1_2"].Address != 0x92 {
			t.Fatal(out.Listing)
		}
	}
	for _, name := range []string{"REVID", "CS0CN0_CSCMPF"} {
		if _, err := compile("efm8sb1", "#include <device.h>\nvoid main(void){ "+name+" = 0; }"); err == nil || !strings.Contains(err.Error(), "const") {
			t.Fatal(name, err)
		}
	}
	for _, header := range []string{"device.h", "efm8sb1.h"} {
		if _, err := compile("classic", "#include <"+header+">\nvoid main(void){}"); err == nil {
			t.Fatal(header)
		}
	}
}

func TestPagedDeviceHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.c")
	compile := func(name, src string) (Output, error) {
		t.Helper()
		dev, err := target.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#include <device.h>\n"+src), 0600); err != nil {
			t.Fatal(err)
		}
		return CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev})
	}
	for _, tc := range []struct{ name, source string }{
		{"efm8bb3", `
 #if !__EFM8BB31F64G__ || !__EFM8BB3__ || !__DJNZ51_FAR_POINTERS__ || defined(__EFM8LB1__)
 #error wrong target
 #endif
 [[djnz51::interrupt(TIMER5_VECTOR)]] void tick(void){ P1_6 = true; }
 void main(void){ P1MDOUT |= 0x70; P2_2 = true; }`},
		{"efm8lb12f64e", `
 #if !__EFM8LB12F64E__ || !__EFM8LB1__ || !__CIP51__
 #error wrong target
 #endif
 [[djnz51::interrupt(TIMER5_VECTOR)]] void tick(void){ P3_0 = true; }
 void main(void){ SFRPAGE=DAC0L_PAGE; DAC0L=42; SFRPAGE=0; TCON_TR1=1; }`},
		{"efm8ub1", `
 #if !__EFM8UB10F16G__ || !__EFM8UB1__
 #error wrong target
 #endif
 [[djnz51::interrupt(I2C0_VECTOR)]] void tick(void){ P1_0 = true; }
 void main(void){ SFRPAGE=USB0XCN_PAGE; USB0XCN=42; }`},
	} {
		out, err := compile(tc.name, tc.source)
		if err != nil {
			t.Fatal(err)
		}
		if out.Image[0x93] != 2 || out.Map.Target.PriorityLevels() != 4 {
			t.Fatal(tc.name, out.Listing)
		}
	}
	for _, tc := range []struct{ name, vector string }{{"efm8sb1", "13"}, {"efm8sb1", "18"}, {"efm8lb1", "20"}, {"efm8ub1", "21"}} {
		if _, err := compile(tc.name, "[[djnz51::interrupt("+tc.vector+")]] void f(void){} void main(void){}"); err == nil {
			t.Fatal(tc)
		}
	}
}
