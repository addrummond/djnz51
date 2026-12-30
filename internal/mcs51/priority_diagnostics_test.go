package mcs51

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestPriorityDiagnostics(t *testing.T) {
	dev, _ := target.Parse("efm8bb3")
	dir := t.TempDir()
	file := filepath.Join(dir, "setup.c")
	const prefix = `#include <device.h>
[[djnz51::interrupt(8)]] void match(void){volatile unsigned char x=1;}
[[djnz51::interrupt(14)]] void timer(void){volatile unsigned char x=2;}
[[djnz51::interrupt(17,1)]] void other(void){}
[[djnz51::interrupt(6)]] void spi(void){volatile unsigned char x=3;}
volatile unsigned char unknown;
void setup(unsigned char bits){
 unsigned char saved=SFRPAGE;
 SFRPAGE=0x10;
 EIP1H=bits;
 EIP2=4;
 SFRPAGE=saved;
}
void main(void){
 EIE1=0x82; EIE2=4; IE=0x40;
`
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"bad", "setup(0x82); IE_EA=1;", 2},
		{"masked", "setup(0x82);", 0},
		{"disabled", "setup(0x82); EIE1=0; IE_EA=1;", 0},
		{"temporary", "setup(0x82); setup(0); IE_EA=1;", 0},
		{"late", "setup(0); IE_EA=1; setup(2);", 1},
		{"alias", "setup(0); EIP1H=0x82; IE_EA=1;", 0},
		{"partial", "setup(unknown); SFRPAGE=0x10; EIP1H|=2; IE_EA=1;", 1},
		{"branch", "setup(0); if(unknown)setup(0x82); IE_EA=1;", 0},
		{"unknown", "setup(unknown); IE_EA=1;", 0},
		{"unknownPage", "setup(0); SFRPAGE=unknown; EIP1H=2; IE_EA=1;", 0},
		{"reset", "IE_EA=1;", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(prefix+tc.body+"\n}"), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := CompileFilesWithOptions([]string{file}, nil, nil, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Warnings) != tc.want {
				t.Fatalf("want %d warnings, got %v", tc.want, out.Warnings)
			}
			if tc.name == "bad" {
				for j, v := range []string{"vector 8 (match", "vector 14 (timer"} {
					for _, part := range []string{v, "setup.c:16", "priority 2, declared 0", "EIP1H at " + file + ":10", "overlapping frames with spi"} {
						if !strings.Contains(out.Warnings[j], part) {
							t.Errorf("missing %s in %s", part, out.Warnings[j])
						}
					}
				}
			}
		})
	}
}

func TestPriorityDiagnosticCache(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	dev, _ := target.Parse("classic")
	const src = `[[djnz51::sfr(0xa8)]] volatile unsigned char enables;
[[djnz51::sbit(0xb8,1)]] volatile _Bool high;
[[djnz51::interrupt(1)]] void tick(void){}
void main(void){
 enables=0x82;
 high=1;
}`
	for _, padding := range []int{0, 1, 1} {
		units := []ir.Unit{{Name: "tick.c", Source: []byte(strings.Repeat("\n", padding) + src)}}
		out, err := c.measure(units, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		loc := fmt.Sprintf("tick.c:%d", 3+padding)
		if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], fmt.Sprintf("tick.c:%d: warning:", 6+padding)) || out.Map.Interrupts[0].Location != loc {
			t.Fatalf("padding %d: %v %+v", padding, out.Warnings, out.Map.Interrupts)
		}
	}
}
