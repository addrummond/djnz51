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
 _Static_assert(CKCON0_T2ML__SYSCLK == 0x10 && TMOD_T1M__MODE2 == 0x20, "timers");
 _Static_assert(ADC0CN0_ADGN__GAIN_0P5 == 4 && SPI0CN0_NSSMD__FMASK == 12, "fields");
 _Static_assert(TMR2RL_PAGE == LEGACY_PAGE && PFE0CN_PAGE == PG2_PAGE, "pages");
 _Static_assert(SFR_TMR2CN0 == 0xc8 && ADC0EOC_IRQn == ADC0_VECTOR, "aliases");
 [[djnz51::interrupt(TIMER5_VECTOR)]] void tick(void){ P1_6 = true; }
 void main(void){
    P1MDOUT |= P1MDOUT_B4__PUSH_PULL;
    P2_B2 = true;
    TMR2RL = 0x1234;
    TMR2CN0_TR2 = 1;
    TMR2CN0_TF2H = 0;
    SPI0CN0_NSSMD1 = 1;
 }`},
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
		if tc.name == "efm8bb3" {
			for name, addr := range map[string]int{"TMR2CN0_TR2": 0xca, "TMR2CN0_TF2H": 0xcf, "TMR2RL": 0xca, "SPI0CN0_NSSMD1": 0xfb} {
				if int(out.Map.Locations[name].Address) != addr {
					t.Fatal(name, out.Map.Locations[name])
				}
			}
		}
		if out.Image[0x93] != 2 || out.Map.Target.PriorityLevels() != 4 {
			t.Fatal(tc.name, out.Listing)
		}
	}
	for _, name := range []string{"DEVICEID", "SCON0_RI"} {
		if _, err := compile("efm8bb3", "void main(void){"+name+"=0;}"); err == nil || !strings.Contains(err.Error(), "const") {
			t.Fatal(name, err)
		}
	}
	for _, tc := range []struct{ name, vector string }{{"efm8sb1", "13"}, {"efm8sb1", "18"}, {"efm8lb1", "20"}, {"efm8ub1", "21"}} {
		if _, err := compile(tc.name, "[[djnz51::interrupt("+tc.vector+")]] void f(void){} void main(void){}"); err == nil {
			t.Fatal(tc)
		}
	}
}
