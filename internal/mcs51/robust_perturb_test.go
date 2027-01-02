package mcs51

import (
	"fmt"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

// Perturb one register at one instruction boundary per execution. The
// branch skips a definition, leaving the first value live only when taken.
func TestRobustDeadRegisters(t *testing.T) {
	for _, branch := range []opcode{opJB, opJNB, opJBC} {
		for r := 2; r <= 7; r++ {
			t.Run(fmt.Sprintf("%s/R%d", branch.String(), r), func(t *testing.T) {
				var a Asm
				a.emit(opMOVRI, r, 37)
				a.emit(opMOVAR, r)
				a.jump(branch, "use", 0x00)
				a.emit(opMOVRI, r, 91)
				a.Label("use")
				a.emit(opADDR, r)
				a.emit(opMOVDA, 0x31)
				a.Label("exit")
				checkRegisterBranch(t, &a, branch, true)
				forwardRegisters(&a)
				checkRegisterBranch(t, &a, branch, false)
			})
		}
	}
}

func checkRegisterBranch(t *testing.T, a *Asm, branch opcode, perturb bool) {
	t.Helper()
	img, labels, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	c := atomicCPU(Output{Image: img})
	run := func(bit byte, pc, reg int) {
		c.Reset()
		clear(c.IRAM[:])
		c.IRAM[0x20] = bit
		for steps := 0; int(c.PC) != labels["exit"]; steps++ {
			if steps > 10 {
				t.Fatal("missed exit")
			}
			if int(c.PC) == pc {
				c.IRAM[reg] ^= 255
			}
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		want := byte(37 + 91)
		taken := bit != 0
		if branch == opJNB {
			taken = !taken
		}
		if taken {
			want = 37 + 37
		}
		if got := c.IRAM[0x31]; got != want {
			t.Fatalf("register branch mismatch: bit=%d PC=%d R%d: got %d want %d\n%s", bit, pc, reg, got, want, lst)
		}
	}
	for bit := range byte(2) {
		run(bit, -1, -1)
	}
	if !perturb {
		return
	}
	refs := a.registerIndex()
	defer refs.release()
	refs.refresh(a.nodes)
	live := registerLiveness(a, refs.positions, nil)
	_, pcs, err := a.layout()
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range a.nodes {
		if n.kind != instructionNode {
			continue
		}
		for reg := 2; reg <= 7; reg++ {
			if live[i]&(1<<reg) == 0 {
				for bit := range byte(2) {
					run(bit, pcs[i], reg)
				}
			}
		}
	}
}

// Only overwrite hardware stack bytes after the instruction releasing
// them has completed. Static frames and active return addresses stay intact.
func TestRobustRetiredStack(t *testing.T) {
	m := buildTestImage(t, `
 typedef unsigned char byte;
 volatile byte input;
 volatile unsigned result;
 [[djnz51::max_depth(8)]] unsigned fold(byte n, unsigned v){
 if(!n)return v;
 unsigned saved=v^((unsigned)n<<8);
 unsigned child=fold(n-1,v*3u+n);
 return child+saved;
 }
 void main(void){byte x=input;result=fold(x&7,x);result+=fold(x&7,x);}`)
	for x := range 256 {
		v := uint16(x)
		var sum uint16
		for n := uint16(x & 7); n > 0; n-- {
			sum += v ^ (n << 8)
			v = v*3 + n
		}
		for _, mask := range []byte{0, 0x55, 0xff} {
			m.start()
			m.write("input", uint64(x))
			retired := 0
			for steps := 0; int(m.cpu.PC) != m.out.Map.Code["@halt"]; steps++ {
				if steps >= 10000 {
					t.Fatal("missed halt")
				}
				sp := int(m.cpu.Direct(0x81))
				if err := m.cpu.Step(); err != nil {
					t.Fatal(err)
				}
				for j := int(m.cpu.Direct(0x81)) + 1; j <= sp; j++ {
					m.cpu.IRAM[j] ^= mask
					retired++
				}
			}
			if x == 7 && retired < 6 {
				t.Fatalf("only %d stack bytes retired\n%s", retired, m.out.Listing)
			}
			if got := m.read("result"); got != uint64(2*(sum+v)) {
				t.Fatalf("input=%d mask=%x got %d want %d", x, mask, got, 2*(sum+v))
			}
		}
	}
}

// Pad a cold branch with distinct volatile stores, then execute both
// sides. Only the sentinel input may observe the last padding byte.
func TestRobustColdBranch(t *testing.T) {
	const head = `typedef unsigned char byte;
 byte left(byte); byte right(byte);
 volatile byte input, result, marker;
 void main(void){
 byte x=input;
 byte a=left(x);
 if(x==173){%s}
 byte b=right(x);
 result=a^b;
 }`
	const helper = `typedef unsigned char byte;
 static volatile byte bias=%d;
 static byte mix(byte x){return x*%d+bias;}
 byte %s(byte x){return mix(x);}`
	var short, long bool
	cases := 0
	sizes := []int{0, 1, 40, 41, 42, 43, 44, 45, 46, 48, 64}
	for _, n := range sizes {
		var body strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&body, "marker=%d;\n", i)
		}
		units := []ir.Unit{
			{Name: "main.c", Source: []byte(fmt.Sprintf(head, body.String()))},
			{Name: "left.c", Source: []byte(fmt.Sprintf(helper, 3, 7, "left"))},
			{Name: "right.c", Source: []byte(fmt.Sprintf(helper, 11, 5, "right"))},
		}
		for _, order := range []string{"012", "021", "102", "120", "201", "210"} {
			t.Run(fmt.Sprintf("stores%d/%s", n, order), func(t *testing.T) {
				perm := []ir.Unit{units[order[0]-'0'], units[order[1]-'0'], units[order[2]-'0']}
				out, err := (buildCache{}).measure(perm, Options{})
				if err != nil {
					t.Fatal(err)
				}
				m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
				if order == "012" {
					cases++
					// An out-of-range CJNE branches over an SJMP to an LJMP.
					for line := range strings.Lines(out.Listing) {
						if strings.Contains(line, " CJNE ") {
							if strings.Contains(line, " 02 80 03 02 ") {
								long = true
							} else {
								short = true
							}
						}
					}
				}
				for x := range 256 {
					m.start()
					m.write("input", uint64(x))
					m.until("@halt")
					want := byte(7*x+3) ^ byte(5*x+11)
					marker := 0
					if x == 173 {
						marker = n
					}
					if m.read("result") != uint64(want) || m.read("marker") != uint64(marker) {
						t.Fatalf("x=%d result=%d marker=%d want %d,%d\n%s", x, m.read("result"), m.read("marker"), want, marker, out.Listing)
					}
				}
			})
		}
	}
	if cases == len(sizes) && (!short || !long) {
		t.Fatal("missing short or expanded CJNE")
	}
}

// The two arrays share a reservation. Poison it at a sequenced marker
// between blocks while the first result is still needed.
func TestRobustRetiredOverlay(t *testing.T) {
	for space, size := range map[string]int{"DATA": 48, "IDATA": 124, "XDATA": 1300} {
		t.Run(space, func(t *testing.T) {
			m := deviceMachine(t, "efm8ub2", fmt.Sprintf(`
 volatile unsigned idx;
 volatile unsigned char marker;
 volatile unsigned result;
 void main(void){
 unsigned i=idx;
 unsigned first;
 {volatile unsigned char a[%d]; a[i]=i+13; first=a[i];}
 marker=1;
 {volatile unsigned char b[%d]; b[i]=i+29; result=3*first+b[i];}
 }`, size, size-1))
			if len(m.out.Map.Overlays) != 1 {
				t.Fatal(m.out.Map.Overlays)
			}
			for name, root := range m.out.Map.Overlays {
				if m.out.Map.Locations[root].Space.String() != space || m.out.Map.StorageBytes[root] != size || m.out.Map.Locations[name] != m.out.Map.Locations[root] {
					t.Fatal(name, root)
				}
				slot := m.slot(root)
				for _, i := range []int{0, size / 2, size - 2} {
					for _, poison := range []byte{0, 0x55, 0xff} {
						m.start()
						m.write("idx", uint64(i))
						for steps := 0; m.read("marker") == 0; steps++ {
							if steps >= 1000 {
								t.Fatal("missed marker")
							}
							if err := m.cpu.Step(); err != nil {
								t.Fatal(err)
							}
						}
						if slot[i] != byte(i+13) {
							t.Fatalf("first store: got %d", slot[i])
						}
						for j := range slot {
							slot[j] = poison
						}
						m.until("@halt")
						want := 3*int(byte(i+13)) + int(byte(i+29))
						if got := m.read("result"); got != uint64(want) {
							t.Fatalf("index=%d poison=%x got %d want %d", i, poison, got, want)
						}
					}
				}
			}
		})
	}
}

// Snapshot a stream of distinct volatile bytes before consuming any of
// them. Increasing the sample count forces live values out of registers.
func TestRobustSnapshotPressure(t *testing.T) {
	var frames []int
	for n := 1; n <= 12; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var src strings.Builder
			src.WriteString(`typedef unsigned char byte;
 [[djnz51::sfr(0xa4)]] volatile byte sample;
 volatile byte result;
 void main(void){byte v=0;
 `)
			for i := range n {
				fmt.Fprintf(&src, "byte s%d=sample;\n", i)
			}
			for i := n - 1; i >= 0; i-- {
				fmt.Fprintf(&src, "v=(v*3)^s%d;\n", i)
			}
			src.WriteString("result=v;}")
			m := buildTestImage(t, src.String())
			frames = append(frames, m.out.Map.Frames["main"])
			for x := range 256 {
				b := &streamBus{addr: 0xa4, next: byte(x)}
				m.cpu.Bus = b
				m.start()
				m.until("@halt")
				var want byte
				for i := n - 1; i >= 0; i-- {
					want = want*3 ^ byte(x+73*i)
				}
				if got := m.read("result"); got != uint64(want) || len(b.trace) != 2*n {
					t.Fatalf("input=%d got %d want %d trace=%x\n%s", x, got, want, b.trace, m.out.Listing)
				}
			}
		})
	}
	if len(frames) == 12 && frames[0] >= frames[11] {
		t.Fatalf("expected frame growth under pressure: %v", frames)
	}
}
