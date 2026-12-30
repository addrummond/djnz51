package mcs51

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/target"
)

func TestBoardRoutes(t *testing.T) {
	// Enumerate in physical pad order independently of the planner.
	bits := []int{-1, 1, 0, -1, -1, -1, -1, 15, 14, 13, 11, 10, -1, 9, 8, 7, 6, 5, 4, 3, 2}
	for _, pair := range [][2]int{{2, 1}, {1, 20}, {20, 14}, {7, 8}, {14, 7}, {2, 3}, {6, 7}, {15, 15}, {9, 13}} {
		a, b := pair[0], pair[1]
		src := fmt.Sprintf(`#include <board/config.h>
static const struct board_config run = {.package=PACKAGE_QFN20,
.pins={[%d]=SMB0_SCL,[%d]=SMB0_SDA},.smbus={SMBUS_MASTER,TIMER2_LOW}};
void main(void){board_apply(&run);}`, b, a)
		got, err := compileSerialSource(t, src)
		if bits[a] < 0 || bits[b] <= bits[a] {
			if err == nil {
				t.Errorf("accepted %v", pair)
			}
			continue
		}
		if err != nil {
			t.Fatal(pair, err)
		}
		skip := 0xffff &^ (1<<bits[a] | 1<<bits[b])
		direct, err := compileSerialSource(t, fmt.Sprintf(`#include <device.h>
void main(void){uint8_t save=SFRPAGE; SFRPAGE=0;
P0=255;P0MDOUT=0;P0MDIN=255;P0SKIP=%d;
P1=239;P1MDOUT=0;P1MDIN=239;P1SKIP=%d;P1SKIP|=16;
XBR2=64;XBR0=4;SMB0CF|=195;SFRPAGE=save;}`, skip&255, skip>>8&239))
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got.Image, direct.Image) {
			t.Errorf("%v residual planning cost\n%s\n%s", pair, got.Listing, direct.Listing)
		}
		c := emu.CPU{Target: got.Map.Target}
		for a, v := range got.Image {
			c.Code[a] = v
		}
		c.Reset()
		c.SetDirect(0xc1, 0x18)
		c.SetDirect(0xa7, 0xf)
		for range 150 {
			pc := c.PC
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
			if pc == c.PC {
				break
			}
		}
		if c.Direct(0xa7) != 15 {
			t.Fatal("page not restored")
		}
		c.SetDirect(0xa7, 0)
		if c.Direct(0xc1) != 0xdb || int(c.Direct(0xd4)) != skip&255 || int(c.Direct(0xd5)) != skip>>8 {
			t.Fatal(pair, "unexpected register state")
		}
	}
}

func TestBoardConflicts(t *testing.T) {
	const src = `#include <board/config.h>
static const struct board_config run = {.package=PACKAGE_QFN20,
.pins={[1]=SMB0_SCL,[2]=SMB0_SDA,[18]=UART0_TX,[17]=UART0_RX},
.uart=UART_FULL,.smbus={SMBUS_MASTER,TIMER1_OVERFLOW},.uart_timer1=1,
.timer1_share=TIMER1_UART_SMBUS};
void main(void){board_apply(&run);}`
	for _, tt := range []struct{ from, to, want string }{
		{"", "", ""}, {"TIMER1_UART_SMBUS", "0", "sharing"}, {"TIMER1_UART_SMBUS", "TIMER1_UART_SMBUS,.timer1_retuned=1", "retuning"},
		{"UART0_RX", "GPIO_LOW", "P0.5"}, {"SMB0_SCL", "GPIO_HIGH", "Missing SMBus"}, {"SMBUS_MASTER,TIMER1_OVERFLOW", "SMBUS_OFF,0", "sharing"},
	} {
		out, err := compileSerialSource(t, strings.Replace(src, tt.from, tt.to, 1))
		if err != nil && len(out.Map.Metadata) != 0 {
			t.Fatalf("rejected plan published metadata: %v", out.Map.Metadata)
		}
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%+v: %v", tt, err)
		}
	}
}

func TestBoardHeaders(t *testing.T) {
	for _, h := range []string{"gpio", "timer", "serial", "smbus", "system", "config"} {
		for _, pattern := range []string{"%s", "#include <device.h>\n%s", "%s\n#include <device.h>"} {
			if _, err := compileSerialSource(t, fmt.Sprintf(pattern, "#include <board/"+h+".h>")+"\nvoid main(void){}"); err != nil {
				t.Fatal(h, err)
			}
		}
	}
	dev, err := target.Parse("efm8lb12f64e")
	if err != nil {
		t.Fatal(err)
	}
	direct := filepath.Join(t.TempDir(), "register.c")
	if err := os.WriteFile(direct, []byte("#include <device.h>\nvoid main(void){P0=0;}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileFilesWithOptions([]string{direct}, nil, nil, Options{Target: dev}); err != nil {
		t.Fatal(err)
	}
	if _, err = CompileFilesWithOptions([]string{"../../benchmarks/board/main.c"}, nil, nil, Options{Target: dev}); err == nil || !strings.Contains(err.Error(), "Unsupported board") {
		t.Fatal(err)
	}
}

func TestBoardHost(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no host C compiler")
	}
	exe := filepath.Join(t.TempDir(), "host")
	cmd := exec.Command(cc, "-std=c11", "-D__EFM8SB1__", "-idirafter", "../cpp/include", "-x", "c", "-", "-o", exe)
	cmd.Stdin = strings.NewReader(`#include <board/config.h>
int main(void){struct board_plan p={0};const struct board_config b={.package=20,.pins={[1]=SMB0_SCL,[2]=SMB0_SDA},.smbus={SMBUS_MASTER,TIMER2_LOW}};
board_resolve(&p,&b);return p.routes!=4||p.skip0!=252;}`)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, log)
	}
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}
}

func TestBoardAcrossUnits(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, s string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const header = `#include <board/config.h>
inline const struct board_config run={
.package=PACKAGE_QFN20,.pins={[1]=SMB0_SCL,[2]=SMB0_SDA},
.smbus={SMBUS_MASTER,TIMER2_LOW}};
`
	const main = `void other(void);
void main(void){board_apply(&run);other();}
`
	const helper = `void other(void){board_apply(&run);}`
	compile := func(paths []string) Output {
		out, err := CompileFilesWithOptions(paths, nil, nil, Options{Target: dev, Listing: &SourceListing{}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	one := compile([]string{write("one.c", header+main+helper)})
	a, b := write("a.c", header+main), write("b.c", header+helper)
	two := compile([]string{a, b})
	if len(two.Image) > len(one.Image) || two.Map.Stack > one.Map.Stack || two.Map.RAM > one.Map.RAM ||
		!slices.Equal(boardTrace(t, one), boardTrace(t, two)) {
		t.Fatalf("unit-dependent image\n%s\n%s", one.Listing, two.Listing)
	}
	if len(two.Map.Metadata) != 76 {
		t.Fatal(len(two.Map.Metadata))
	}
	seen := map[string]bool{}
	for _, loc := range two.Map.Metadata[0].Sources {
		seen[loc.File] = true
	}
	if !seen[a] || !seen[b] {
		t.Fatal(two.Map.Metadata[0])
	}
	write("b.c", strings.Replace(header, "TIMER2_LOW", "TIMER2_HIGH", 1)+helper)
	if _, err := CompileFilesWithOptions([]string{a, b}, nil, nil, Options{Target: dev}); err == nil || !strings.Contains(err.Error(), "initializer differs") {
		t.Fatal(err)
	}
}

func TestBoardPublication(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"../../benchmarks/board/main.c"}
	plain, err := CompileFilesWithOptions(paths, nil, []string{"BOARD_NO_METADATA"}, Options{Target: dev})
	if err != nil {
		t.Fatal(err)
	}
	for _, listing := range []*SourceListing{nil, {}} {
		out, err := CompileFilesWithOptions(paths, nil, nil, Options{Target: dev, Listing: listing})
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(out.Image, plain.Image) || out.Map.RAM != plain.Map.RAM || out.Map.Stack != plain.Map.Stack || len(plain.Map.Metadata) != 0 || len(out.Map.Metadata) != 152 {
			t.Fatal("publication changed firmware or lost metadata")
		}
	}
}

type boardBus [][2]byte

func (b *boardBus) ReadSFR(_ byte, v byte) byte { return v }

func (b *boardBus) WriteSFR(addr, old, v byte) {
	switch addr {
	case 0x80, 0x90, 0xa4, 0xa5, 0xa7, 0xc1, 0xd4, 0xd5, 0xe1, 0xe2, 0xe3, 0xf1, 0xf2:
		*b = append(*b, [2]byte{addr, v})
	}
}

func boardTrace(t *testing.T, out Output) boardBus {
	var b boardBus
	c := emu.CPU{Target: out.Map.Target, Bus: &b}
	for a, v := range out.Image {
		c.Code[a] = v
	}
	c.Reset()
	for range 200 {
		pc := c.PC
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if c.PC == pc && len(b) > 0 {
			return b
		}
	}
	t.Fatal("did not observe board writes and return")
	return nil
}
