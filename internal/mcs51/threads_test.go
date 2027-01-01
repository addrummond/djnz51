package mcs51

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func threadBuild(t *testing.T, file string, n int) Output {
	t.Helper()
	return threadBuildMode(t, file, n, false)
}
func testSwitchModes(t *testing.T, check func(*testing.T, bool)) {
	t.Run("compact", func(t *testing.T) { check(t, false) })
	t.Run("fast", func(t *testing.T) { check(t, true) })
}

func threadSources(fast bool, files ...string) []string {
	if fast {
		return append(files, "testdata/threads/hot.c")
	}
	return files
}

func threadBuildMode(t *testing.T, file string, n int, fast bool) Output {
	t.Helper()
	dev, _ := target.Parse("efm8lb12f64e")
	out, err := CompileFilesWithOptions(threadSources(fast, file), nil, nil, Options{Target: dev, Threads: n})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func threadCPU(out Output) *emu.CPU {
	c := atomicCPU(out)
	c.Target = out.Map.Target
	c.Reset()
	return c
}
func TestThreadToken(t *testing.T) {
	out := threadBuild(t, "../../benchmarks/threads/token.c", 2)
	for _, period := range []int{0, 357, 503, 809} {
		c := threadCPU(out)
		done := out.Map.Data["done"]
		for j := 0; j < 100000 && c.IRAM[done] == 0; j++ {
			if period != 0 && j%period == 0 {
				c.SetDirect(0x88, c.Direct(0x88)|32)
			}
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
			if !threadSPFits(out.Map, int(c.Direct(0x81))) {
				t.Fatal("stack overflow")
			}
		}
		if (period == 0 && (c.IRAM[done] != 0 || c.IRAM[out.Map.Data["token"]] != 1)) || (period > 0 && (c.IRAM[done] != 42 || c.IRAM[out.Map.Data["exchanges"]] != 10)) {
			t.Fatalf("period %d pc=%x IE=%x sp=%x RAM %v X %v", period, c.PC, c.Direct(0xa8), c.Direct(0x81), c.IRAM[:65], c.XRAM[:48])
		}
	}
}

// Start with two live, equal-depth stacks. Measure every instruction
// boundary from tick acceptance until the next foreground instruction.
func TestThreadLatency(t *testing.T) {
	testSwitchModes(t, checkThreadLatency)
}

// Reserve enough upper RAM to exercise stack copying with small programs.
func buildSwappingThreads(t *testing.T, file string, fast bool) Output {
	t.Helper()
	dev, _ := target.Parse("efm8lb12f64e")
	out, err := CompileFilesWithOptions(threadSources(fast, file, "testdata/threads/reserve.c"), nil, nil, Options{Target: dev, Threads: 2})
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Scheduler.Resident {
		t.Fatal("expected stack swapping")
	}
	return out
}

func checkThreadLatency(t *testing.T, fast bool) {
	out := buildSwappingThreads(t, "../../benchmarks/threads/token.c", fast)
	measureThreadLatency(t, out, []int{16, 17, 32, 63, 64})
}

func TestThreadTransferSelection(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	files := threadSources(true, "../../benchmarks/threads/token.c", "testdata/threads/reserve.c")
	build := func(level int) Output {
		t.Helper()
		out, err := MeasureFilesWithOptions(files, nil, nil, Options{Target: dev, Threads: 2, SpeedLimit: &level})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	compact := build(0)
	fast := build(2)
	if _, ok := fast.Map.Code["@exchange.byte.last"]; !ok || len(fast.Image) <= len(compact.Image) {
		t.Fatal("hot tick did not select paired stack transfers")
	}
	if !maps.Equal(build(1).Image, compact.Image) {
		t.Fatal("level 1 expanded stack transfers")
	}
	// Force the linker to exhaust size alternatives before setting the
	// exact flash limit, including gaps between interrupt vectors.
	dev.FlashBytes = 1
	compact = build(0)
	for addr := range compact.Image {
		dev.FlashBytes = max(dev.FlashBytes, int(addr)+1)
	}
	if got := build(2); got.CheckFlash() != nil || !maps.Equal(got.Image, compact.Image) {
		t.Fatal("expected compact transfers at flash limit")
	}
}

func TestThreadResidentLatency(t *testing.T) {
	out := threadBuild(t, "../../benchmarks/threads/token.c", 2)
	if !out.Map.Scheduler.Resident {
		t.Fatal("expected resident stacks")
	}
	measureThreadLatency(t, out, []int{16, 17, 20})
}

func measureThreadLatency(t *testing.T, out Output, depths []int) {
	var first uint64
	for _, n := range depths {
		c := threadCPU(out)
		m := out.Map
		s := m.Scheduler
		base := max(m.StackBase, m.RAM)
		c.IRAM[m.Data["__state"]] = 2
		c.IRAM[m.Data["__state"]+1] = 2
		c.IRAM[s.Remaining] = 1
		c.SetDirect(0x81, byte(base-1+n-16))
		c.SetDirect(0xa8, 0x8a)
		c.SetDirect(0x88, 32)
		c.PC = 0x7777
		at := s.Slots[0].XDATA + s.SharedBytes
		if s.Resident {
			top := s.Slots[1].StackBase + n - 1
			c.XRAM[at] = byte(top)
			c.IRAM[top-15], c.IRAM[top-14] = 0x77, 0x77
		} else {
			c.XRAM[at] = byte(n)
			c.XRAM[at+n-15] = 0x77
			c.XRAM[at+n-14] = 0x77
		}
		var masked, peak uint64
		var waits [2]uint64
		for j := 0; j < 2000; j++ {
			if j > 0 && c.PC == 0x7777 {
				break
			}
			for pri := 0; pri < 2; pri++ {
				probe := *c
				probe.SetDirect(0xb8, byte(pri<<3))
				probe.SetDirect(0x88, probe.Direct(0x88)|128)
				for k := 0; k < 2000; k++ {
					if err := probe.Step(); err != nil {
						t.Fatal(err)
					}
					if probe.Interrupt && probe.PC == 27 {
						waits[pri] = max(waits[pri], probe.Cycles-c.Cycles)
						break
					}
					if k == 1999 {
						t.Fatal("interrupt timeout")
					}
				}
			}
			before := c.Cycles
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
			if c.Direct(0xa8)&128 == 0 {
				masked += c.Cycles - before
				peak = max(peak, masked)
			} else {
				masked = 0
			}
		}
		if c.PC != 0x7777 || c.IRAM[m.Data["__current"]] != 1 {
			t.Fatalf("failed %d pc %x", n, c.PC)
		}
		if s.Resident && first != 0 && c.Cycles != first {
			t.Fatal("resident switch duration depends on depth")
		}
		first = c.Cycles
		t.Logf("%d bytes: total %d masked %d equal/high %v flash %d direct %d stack %d", n, c.Cycles, peak, waits, len(out.Image), m.RAM, m.Stack)
	}
}

func exerciseThreads(t *testing.T, out Output, period int, want byte) {
	t.Helper()
	c := threadCPU(out)
	loc := out.Map.Locations["done"]
	for j := 0; j < 500000; j++ {
		if period > 0 && j%period == 0 {
			c.SetDirect(0x88, c.Direct(0x88)|32)
		}
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if !threadSPFits(out.Map, int(c.Direct(0x81))) {
			t.Fatal("stack overflow")
		}
		if c.IRAM[loc.Address] != 0 {
			if c.IRAM[loc.Address] != want {
				t.Fatalf("got %d want %d", c.IRAM[loc.Address], want)
			}
			stack := out.Map.Stack
			for _, slot := range out.Map.Scheduler.Slots[1:] {
				stack += slot.StackBytes
			}
			t.Logf("period %d cycles %d code %d DATA %d stack %d XDATA %d resident %t", period, c.Cycles, len(out.Image), out.Map.RAM, stack, out.Map.Placement.ExternalEnd, out.Map.Scheduler.Resident)
			return
		}
	}
	t.Fatalf("period %d pc=%x IE=%x sp=%x RAM %v", period, c.PC, c.Direct(0xa8), c.Direct(0x81), c.IRAM[:128])
}
func TestThreadProducer(t *testing.T) {
	testSwitchModes(t, checkThreadProducer)
}

func checkThreadProducer(t *testing.T, fast bool) {
	out := threadBuildMode(t, "../../benchmarks/threads/producer.c", 2, fast)
	if !out.Map.Scheduler.Resident {
		t.Fatal("expected resident stacks")
	}
	swapped := buildSwappingThreads(t, "../../benchmarks/threads/producer.c", fast)
	for _, p := range []int{0, 587, 2003} {
		exerciseThreads(t, out, p, 45)
		exerciseThreads(t, swapped, p, 45)
	}
}

func TestThreadLibrary(t *testing.T) {
	for name, want := range map[string]byte{"calendar": 42, "reuse": 45, "tss": 14, "sleep": 10, "timed": 6, "mutex": 42} {
		t.Run(name, func(t *testing.T) {
			out := threadBuild(t, "testdata/threads/"+name+".c", 2)
			exerciseThreads(t, out, 1589, want)
		})
	}
}

func TestThreadSwitches(t *testing.T) {
	testSwitchModes(t, checkThreadSwitches)
}

func checkThreadSwitches(t *testing.T, fast bool) {
	for _, tc := range []struct {
		file            string
		slots           int
		want            byte
		requireResident bool
	}{
		{"../../benchmarks/threads/pingpong.c", 2, 64, true},
		{"../../benchmarks/threads/deep.c", 2, 36, true},
		{"testdata/threads/pool.c", 3, 24, false},
		{"testdata/threads/three.c", 3, 42, true},
		{"testdata/threads/reuse.c", 2, 45, true},
	} {
		t.Run(tc.file, func(t *testing.T) {
			out := threadBuildMode(t, tc.file, tc.slots, fast)
			if tc.requireResident && !out.Map.Scheduler.Resident {
				t.Fatal("expected resident stacks")
			}
			for _, p := range []int{0, 509, 1231} {
				exerciseThreads(t, out, p, tc.want)
			}
			if tc.slots == 2 {
				exerciseThreads(t, buildSwappingThreads(t, tc.file, fast), 0, tc.want)
			}
		})
	}
}

// Inject both sources independently at every boundary of the first
// preemptive dispatch and of a voluntary exchange with live recursive
// frames. No periodic timer is needed to complete the rest of this test.
func TestThreadInterruptWindows(t *testing.T) {
	testSwitchModes(t, checkThreadInterruptWindows)
}

func checkThreadInterruptWindows(t *testing.T, fast bool) {
	const file = "../../benchmarks/threads/deep.c"
	checkWindows(t, threadBuildMode(t, file, 2, fast))
	checkWindows(t, buildSwappingThreads(t, file, fast))
}

func checkWindows(t *testing.T, out Output) {
	m := out.Map
	c := threadCPU(out)
	started := false
	count := 0
	for j := 0; j < 20000; j++ {
		if !started && c.IRAM[m.Data["__state"]+1] == 1 && c.Direct(0xa8)&128 != 0 {
			started = true
			c.SetDirect(0x88, 32)
		}
		if c.IRAM[m.Data["done"]] != 0 {
			break
		}
		if started {
			for _, flag := range []byte{32, 128} {
				probe := *c
				probe.SetDirect(0x88, probe.Direct(0x88)|flag)
				for k := 0; k < 16000 && probe.IRAM[m.Data["done"]] == 0; k++ {
					if err := probe.Step(); err != nil {
						t.Fatal(err)
					}
					if !threadSPFits(m, int(probe.Direct(0x81))) {
						t.Fatalf("stack overflow after %04x", c.PC)
					}
				}
				if probe.IRAM[m.Data["done"]] != 36 || flag == 128 && probe.IRAM[m.Data["high"]] != 1 {
					t.Fatalf("source %02x at %04x: pc=%04x done=%d high=%d", flag, c.PC, probe.PC, probe.IRAM[m.Data["done"]], probe.IRAM[m.Data["high"]])
				}
				count++
			}
		}
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if count < 1000 || c.IRAM[m.Data["done"]] != 36 {
		t.Fatal(count)
	}
	t.Logf("%d injected requests", count)
}

func TestThreadDiagnostics(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	tmp := filepath.Join(t.TempDir(), "invalid.c")
	for _, tc := range []struct{ body, want string }{
		{`thread_local int fn(void); void main(void){}`, "RAM object"},
		{`thread_local int i; extern int i; void main(void){}`, "conflicting"},
		{`thread_local int i; static int *const p=&i; void main(void){}`, "thread-local address"},
		{`thread_local int i; int *p=&i; void main(void){}`, "thread-local address"},
		{`void main(void){thread_local int x;}`, "invalid local declaration"},
		{"void main(void){djnz51_scheduler_tick();}", "missing firmware"},
		{"[[djnz51::interrupt(1,1)]] void tick(void){djnz51_scheduler_tick();} void main(void){}", "lowest-priority"},
		{"[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();thrd_yield();} void main(void){}", "cannot yield"},
		{"[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();} void main(void){IE=0;thrd_yield();}", "requires enabled"},
		{"[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();} void main(void){IE_EA=0;thrd_yield();}", "requires enabled"},
		{"void helper(void){djnz51_scheduler_tick();} [[djnz51::interrupt(1)]] void tick(void){helper();} void main(void){}", "direct call"},
	} {
		if err := os.WriteFile(tmp, []byte("#include <threads.h>\n#include <djnz51/threads.h>\n#include <efm8lb1.h>\nconst unsigned djnz51_tick_hz = 1000;\n"+tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := CompileFilesWithOptions([]string{tmp}, nil, nil, Options{Target: dev, Threads: 2})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v want %q for %s", err, tc.want, tc.body)
		}
	}
}

// An auto-reload timer runs on a fixed clock grid. Masked overflows
// coalesce into a single pending TF0 regardless of the service delay.
func TestThreadClock(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	config := filepath.Join(t.TempDir(), "slice.c")
	if err := os.WriteFile(config, []byte("const unsigned djnz51_quantum = 5;"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := CompileFilesWithOptions([]string{"../../benchmarks/threads/deep.c", config}, nil, nil, Options{Target: dev, Threads: 3})
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	s := m.Scheduler
	c := threadCPU(out)
	c.PC = 0x7000
	c.Code[c.PC] = 0x80
	c.Code[c.PC+1] = 0xfe
	c.SetDirect(0x81, byte(max(m.StackBase, m.RAM)-1))
	c.SetDirect(0xa8, 2)
	c.IRAM[m.Data["__state"]] = 2
	c.IRAM[s.Remaining] = 5
	const timerHz = 24500000
	period := uint64(timerHz / s.TickHz)
	var next, serviced uint64 = period, 0
	var overflows, entries int
	for c.Cycles < period*8-10 {
		if c.Cycles >= next {
			next += period
			overflows++
			c.SetDirect(0x88, c.Direct(0x88)|32)
		}
		if overflows == 3 && c.Cycles >= 3*period+period/2 && c.Direct(0xa8) == 2 {
			c.SetDirect(0xa8, 0x82)
		}
		before := c.Cycles
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if c.Interrupt {
			entries++
			serviced = before
			if entries > 1 && before-uint64(entries+2)*period > 5 {
				t.Fatal("timer phase drift", entries, before)
			}
		}
		if c.PC == 0x7000 && serviced != 0 {
			if entries == 1 {
				t.Logf("no-switch tick %d clocks, first service delayed %d clocks", c.Cycles-serviced, serviced-period)
			}
			serviced = 0
			if int(c.IRAM[s.Remaining]) != 5-entries%5 {
				t.Fatalf("slice %d after %d ticks", c.IRAM[s.Remaining], entries)
			}
		}
	}
	if entries != 5 || overflows != 7 || c.IRAM[m.Locations["ticks"].Address] != 5 || c.XRAM[s.Slots[0].XDATA] != 0 {
		t.Fatalf("overflow=%d entries=%d ticks=%v %d x=%d", overflows, entries, m.Locations["ticks"], c.IRAM[m.Locations["ticks"].Address], c.XRAM[s.Slots[0].XDATA])
	}
}

func TestThreadReservations(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	opts := Options{Target: dev, Threads: 2}
	files := []string{"../../benchmarks/threads/sb1.c"}
	out, err := CompileFilesWithOptions(files, nil, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	s := m.Scheduler
	if s == nil || len(s.Slots) != 2 || s.Slots[0].FrameEnd > s.Slots[1].FrameBase || m.Stack < s.SwitchBytes+17 {
		t.Fatal(s)
	}
	// Stop at timer enablement. This CPU model does not advance Timer 2.
	c := threadCPU(out)
	for j := 0; j < 10000 && c.Direct(0xa8) != 0xa0; j++ {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	reload := int(c.Direct(0xcb))<<8 | int(c.Direct(0xca))
	if c.Direct(0xa8) != 0xa0 || c.Direct(0x8e) != 0x10 || c.Direct(0xc8) != 4 || (65536-reload)*s.TickHz != 2500000 {
		t.Fatalf("wrong internal Timer 2 configuration, reload %x", reload)
	}
	// Another layout may fit when the cheapest flash image does not.
	// Check each successful reservation, then try one byte less.
	for limit := m.Placement.ExternalEnd - 1; ; {
		opts.Target.XDATABytes = limit
		smaller, fail := CompileFilesWithOptions(files, nil, nil, opts)
		if fail != nil {
			if !strings.Contains(fail.Error(), "XDATA") {
				t.Fatal(fail)
			}
			break
		}
		end := smaller.Map.Placement.ExternalEnd
		ss := smaller.Map.Scheduler
		if end > limit || end < max(ss.Slots[0].Bytes, ss.Slots[1].Bytes) {
			t.Fatalf("invalid reservation %d for %d bytes", end, limit)
		}
		limit = end - 1
	}
	for _, bad := range []Options{{}, {Threads: 1}, {Threads: 17}} {
		if _, err := bad.threadRuntime(); err == nil {
			t.Fatal("invalid scheduler options accepted", bad)
		}
	}
}

// A dynamically disabled source must never be enabled by a yield.
func TestThreadMaskTrap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mask.c")
	src := `#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>
const unsigned djnz51_tick_hz = 1000;
volatile unsigned char mask;
[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();}
void main(void){IE=mask; thrd_yield(); for(;;){}}
`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out := threadBuild(t, path, 2)
	c := threadCPU(out)
	for range 2000 {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if c.Direct(0xa8) != 0 {
			t.Fatal("yield enabled interrupts")
		}
	}
	if int(c.PC) != out.Map.Code["@thread.trap"] {
		t.Fatalf("missed mask trap at %x", c.PC)
	}
}

func TestThreadPortable(t *testing.T) {
	paths, err := filepath.Glob("testdata/threads/portable/*.c")
	if err != nil || len(paths) == 0 {
		t.Fatal("missing portable thread tests", err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			n := 2
			if filepath.Base(path) == "broadcast.c" {
				n = 3
			}
			out := threadBuild(t, path, n)
			for _, p := range []int{0, 487, 1567} {
				exerciseThreads(t, out, p, 42)
			}
		})
	}
}

// Returning from main ends the firmware. An explicit thrd_exit leaves
// the scheduler alive until the final worker exits, even if asleep.
func TestThreadTermination(t *testing.T) {
	for _, tc := range []struct {
		name, finish string
		want         byte
	}{
		{"return", "return;", 1},
		{"exit", "thrd_yield();thrd_exit(0);", 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "finish.c")
			src := `#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>
const unsigned djnz51_tick_hz = 1000;
[[djnz51::data]] volatile unsigned char done;
[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();}
int work(void *arg){
 struct timespec d={0,10000000L};
 done=2;
 if(thrd_sleep(&d,0)==0)done=42;
 return 0;
}
void main(void){thrd_t t;done=1;thrd_create(&t,work,0);IE=0x82;` + tc.finish + "}"
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			out := threadBuild(t, path, 2)
			c := threadCPU(out)
			halts := HaltPCs(out.Map.Code)
			for j := 0; j < 50000 && !slices.Contains(halts, c.PC); j++ {
				if j%1000 == 999 {
					c.SetDirect(0x88, c.Direct(0x88)|32)
				}
				if err := c.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if got := c.IRAM[out.Map.Data["done"]]; got != tc.want || c.Direct(0xa8)&128 != 0 || !slices.Contains(halts, c.PC) {
				t.Fatalf("done=%d IE=%x PC=%x", got, c.Direct(0xa8), c.PC)
			}
		})
	}
}

func TestThreadExternalTLS(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	dir := t.TempDir()
	var files []string
	for name, src := range map[string]string{
		"main.c": `#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>
const unsigned djnz51_tick_hz = 1000;
[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();}
[[djnz51::data]] volatile unsigned char done;
extern thread_local int counter;
int work(void *);
void main(void){
 thrd_t a,b;
 int x,y;
 counter=20;
 IE=0x82;
 thrd_create(&a,work,0);
 thrd_create(&b,work,0);
 thrd_join(a,&x);
 thrd_join(b,&y);
 done=counter+x+y;
 for(;;){}
}`,
		"work.c": `#include <threads.h>
#ifdef djnz51_scheduler_tick
#error <threads.h> must not expose the scheduler macro
#endif
_Thread_local int counter=10;
int work(void *arg){
 extern _Thread_local int counter;
 ++counter;
 thrd_yield();
 return counter;
}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	out, err := CompileFilesWithOptions(files, nil, nil, Options{Target: dev, Threads: 3})
	if err != nil {
		t.Fatal(err)
	}
	exerciseThreads(t, out, 431, 42)
}

// Timer 2 is exercised on silicon. Keep all configurations linkable
// on the small SB1 and keep the sentinel outside the reserved stack.
func TestThreadStressImages(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	for _, tc := range []struct {
		file      string
		slots, hz int
		defines   []string
	}{
		{"digits.c", 2, 5000, nil},
		{"endurance.c", 3, 2170, nil},
		{"endurance.c", 3, 3333, []string{"PERIOD=750", "ROUNDS=1024UL"}},
		{"stress.c", 2, 1000, nil},
		{"stress.c", 2, 1000, []string{"LIFECYCLE=1"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			out, err := CompileFilesWithOptions([]string{"../../benchmarks/threads/" + tc.file}, nil, tc.defines, Options{Target: dev, Threads: tc.slots})
			if err != nil {
				t.Fatal(err)
			}
			if s := out.Map.Scheduler; s.TickHz != tc.hz || s.Quantum != 1 {
				t.Fatalf("unexpected timing: %+v", s)
			}
			if tc.file == "digits.c" {
				if len(out.Warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", out.Warnings)
				}
				// The format interpreter should specialize without expanding
				// every diagnostic string into separate putchar calls.
				if len(out.Image) > 3350 {
					t.Fatalf("digits image grew to %d bytes", len(out.Image))
				}
				if out.Map.Scheduler.SharedBytes == 0 || out.Map.FunctionBytes["vprintf.irq1"] != 0 {
					t.Fatal("expected one shared formatter")
				}
				if out.Map.FunctionBytes["divide"] == 0 || out.Map.FunctionBytes["divide.irq1"] != 0 || out.Map.FunctionBytes["cnd_wait.irq1"] != 0 {
					t.Fatal("expected shared division and condition wait bodies")
				}
				// The only mutex is plain. Leave room for layout changes
				// while guarding against a return of the recursive path.
				if n := out.Map.FunctionBytes["u1.trylock_locked"]; n > 30 {
					t.Fatalf("plain mutex trylock grew to %d bytes", n)
				}
				if n := out.Map.FunctionBytes["vprintf"]; n > 150 {
					t.Fatalf("specialized formatter grew to %d bytes", n)
				}
				listed, err := CompileFilesWithOptions([]string{"../../benchmarks/threads/digits.c"}, nil, nil, Options{Target: dev, Threads: tc.slots, Listing: new(SourceListing)})
				if err != nil {
					t.Fatal(err)
				}
				// All four literals fit in one CODE table. Count thread
				// copies as well as specializations for distinct bases.
				count := 0
				for name := range listed.Map.FunctionBytes {
					if name == "puts" || strings.HasPrefix(name, "puts.") {
						count++
					}
				}
				args := listed.Conventions["puts"].Pointers
				if count != 1 || len(args) != 1 || args[0].OffsetBytes != 1 {
					t.Fatalf("want one puts with a byte offset, got %d bodies and %+v", count, args)
				}
				// The UART hook accepts the low byte and always succeeds.
				// Leave room for different register and page layouts.
				if n := listed.Map.FunctionBytes["puts"]; n > 22 {
					t.Fatalf("expected a compact single-read puts loop, got %d bytes", n)
				}
				if !equalImage(listed.Image, out.Image) {
					t.Fatal("listing changed the shared image")
				}
			}
			if tc.file == "endurance.c" && out.Map.Placement.IndirectEnd > 0xfe {
				t.Fatal("sentinel overlaps allocated IDATA")
			}
		})
	}
}

func TestThreadSharedFrames(t *testing.T) {
	testSwitchModes(t, checkThreadSharedFrames)
}

func checkThreadSharedFrames(t *testing.T, fast bool) {
	const path = "testdata/threads/shared.c"
	out := threadBuildMode(t, path, 3, fast)
	s := out.Map.Scheduler
	if s.SharedBytes == 0 || out.Map.FunctionBytes["u0.mix"] == 0 || out.Map.FunctionBytes["u0.mix.irq1"] != 0 {
		t.Fatalf("missing shared frame: %+v %v", s, out.Map.FunctionBytes)
	}
	for _, period := range []int{0, 317, 517, 1009, 2027} {
		exerciseThreads(t, out, period, 42)
	}
	// Leave room for private stacks but not the exchanged frame area.
	dev := out.Map.Target
	dev.XDATABytes = out.Map.Placement.ExternalEnd - len(s.Slots)*s.SharedBytes
	fallback, err := CompileFilesWithOptions(threadSources(fast, path), nil, nil, Options{Target: dev, Threads: 3})
	if err != nil {
		t.Fatal(err)
	}
	if fallback.Map.Scheduler.SharedBytes != 0 {
		t.Fatal("shared image exceeds XDATA budget")
	}
	exerciseThreads(t, fallback, 1201, 42)
}

// Compare complete images so a hidden constant table, startup copy or
// division helper counts against the source-configured timer reload.
func TestThreadTimingImage(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	dir := t.TempDir()
	app := filepath.Join(dir, "timer.c")
	config := filepath.Join(dir, "config.c")
	if err := os.WriteFile(config, []byte(`
const unsigned djnz51_tick_hz = 5000;
const unsigned djnz51_quantum = 3;
`), 0600); err != nil {
		t.Fatal(err)
	}
	build := func(reload string) Output {
		t.Helper()
		src := `#include <djnz51/threads.h>
volatile unsigned reload;
[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();}
void main(void){reload = ` + reload + `; for(;;){}}
`
		if err := os.WriteFile(app, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := CompileFilesWithOptions([]string{app, config}, nil, nil, Options{Target: dev, Threads: 2})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	got := build("65536UL - 24500000UL / djnz51_tick_hz")
	want := build("60636u")
	if !equalImage(got.Image, want.Image) {
		t.Fatal("linked timer reload differs from literal image")
	}
}

func TestThreadTimingDefinitions(t *testing.T) {
	dev, _ := target.Parse("efm8lb12f64e")
	dir := t.TempDir()
	app := filepath.Join(dir, "app.c")
	config := filepath.Join(dir, "config.c")
	if err := os.WriteFile(app, []byte(`#include <djnz51/threads.h>
[[djnz51::interrupt(1)]] void tick(void){djnz51_scheduler_tick();}
void main(void){for(;;){}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	const hz = "const unsigned djnz51_tick_hz = 32767;"
	for _, tc := range []struct{ src, want string }{
		{"", "djnz51_tick_hz"},
		{"const unsigned djnz51_tick_hz = 0;", "1..32767"},
		{"const unsigned djnz51_tick_hz = 32768u;", "1..32767"},
		{"unsigned djnz51_tick_hz = 1000;", "djnz51_tick_hz"},
		{hz + hz, "duplicate"},
		{hz + "const unsigned djnz51_quantum = 0;", "1..255"},
		{hz + "const unsigned djnz51_quantum = 256;", "1..255"},
		{hz + "const unsigned djnz51_quantum = 255;", ""},
	} {
		if err := os.WriteFile(config, []byte(tc.src), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := CompileFilesWithOptions([]string{app, config}, nil, nil, Options{Target: dev, Threads: 2})
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%q: got %v, want %q", tc.src, err, tc.want)
			}
		} else if err != nil {
			t.Fatal(err)
		} else if s := out.Map.Scheduler; s.TickHz != 32767 || s.Quantum != 255 {
			t.Fatalf("unexpected scheduler settings: %+v", s)
		}
	}
}

func TestThreadPrivateWindow(t *testing.T) {
	testSwitchModes(t, func(t *testing.T, fast bool) {
		out := threadBuildMode(t, "testdata/threads/swapped.c", 16, fast)
		s := out.Map.Scheduler
		if s.Resident {
			t.Fatal("16 stacks cannot fit in IDATA")
		}
		for _, slot := range s.Slots {
			if slot.FrameBase != s.Remaining-s.SharedBytes {
				t.Fatalf("expected swapped private frame for %s", slot.Root)
			}
		}
		for _, period := range []int{0, 1777, 3203} {
			exerciseThreads(t, out, period, 42)
		}
	})
}

func TestThreadBusyBee(t *testing.T) {
	dev, _ := target.Parse("efm8bb31f64g")
	for file, n := range map[string]int{"bb3.c": 16, "digits.c": 2, "bb3_rate.c": 2} {
		t.Run(file, func(t *testing.T) {
			out, err := CompileFilesWithOptions([]string{"../../benchmarks/threads/" + file}, nil, nil, Options{Target: dev, Threads: n})
			if err != nil {
				t.Fatal(err)
			}
			s := out.Map.Scheduler
			if len(s.Slots) != n {
				t.Fatalf("expected %d slots, got %d", n, len(s.Slots))
			}
			if file == "bb3.c" {
				for _, name := range []string{"u0.ring", "__thread_run", "thrd_exit"} {
					for fn := range out.Map.FunctionBytes {
						if strings.HasPrefix(fn, name+".irq") {
							t.Fatalf("duplicate worker code: %s", fn)
						}
					}
				}
			}
		})
	}
}

// Measure dispatch after the interrupt wrapper has saved the registers.
// Check equal and unequal stack depths with distinct frame patterns.
func TestThreadFrameLatency(t *testing.T) {
	testSwitchModes(t, func(t *testing.T, fast bool) {
		dev, _ := target.Parse("efm8bb31f64g")
		out, err := CompileFilesWithOptions(threadSources(fast, "../../benchmarks/threads/digits.c"), nil, nil, Options{Target: dev, Threads: 2})
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		s := m.Scheduler
		if s.Resident || s.SharedBytes == 0 {
			t.Fatal("expected a swapped stack with a shared frame")
		}
		c := threadCPU(out)
		c.IRAM[m.Data["__state"]] = 2
		c.IRAM[m.Data["__state"]+1] = 2
		const n = switchBytes - 2
		base := max(m.StackBase, m.RAM)
		window := c.IRAM[s.Remaining-s.SharedBytes : s.Remaining]
		for j := range window {
			window[j] = byte(j + 1)
		}
		if !s.Exchange {
			t.Fatal("expected two-slot exchange")
		}
		at := s.Slots[1].XDATA + s.SharedBytes
		for j := range window {
			c.XRAM[s.Slots[0].XDATA+j] = byte(255 - j)
		}
		c.XRAM[at] = byte(n)
		c.XRAM[at+1], c.XRAM[at+2] = 0x77, 0x77
		incoming := n
		for turn, outgoing := range []int{n, n, n + 7, n} {
			c.PC = uint16(m.Code["@dispatch"])
			c.SetDirect(0x81, byte(base+outgoing-2))
			pc := base + outgoing - n
			c.IRAM[pc], c.IRAM[pc+1] = 0x77, 0x77
			start := c.Cycles
			for j := 0; j < 5000 && c.PC != 0x7777; j++ {
				if err := c.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if c.PC != 0x7777 || c.IRAM[m.Data["__current"]] != byte(1-turn%2) {
				t.Fatal("dispatch failed")
			}
			if c.XRAM[at] != byte(outgoing) || c.Direct(0x81) != byte(base+incoming-n-1) {
				t.Fatalf("wrong stack length after %d -> %d exchange", outgoing, incoming)
			}
			incoming = outgoing
			for j, v := range window {
				want := byte(255 - j)
				if turn%2 == 1 {
					want = byte(j + 1)
				}
				if v != want {
					t.Fatalf("turn %d byte %d got %d want %d", turn, j, v, want)
				}
			}
			t.Logf("frame %d clocks %d flash %d XDATA %d", s.SharedBytes, c.Cycles-start, len(out.Image), m.Placement.ExternalEnd)
		}
	})
}

func TestSchedulerVolatileBytes(t *testing.T) {
	m := Map{Scheduler: &Scheduler{Remaining: 90, Busy: 91}}
	m.Placement.DirectEnd = 32
	safe := registerInputs(&ir.Program{}, m, nil, nil, nil)
	if safe.has(90) || safe.has(91) || !safe.has(89) || !safe.has(92) {
		t.Fatal(safe)
	}
}

func TestThreadImageCache(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	opts := Options{Target: dev, Threads: 2}
	units, err := preprocess(threadSources(true, "../../benchmarks/threads/sb1.c"), nil, append(dev.Defines(), opts.threadDefines()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	cache := buildCache{dir: t.TempDir()}
	for _, level := range []int{0, 2} {
		opts.SpeedLimit = &level
		var cold Output
		for _, warm := range []bool{false, true} {
			opts.Stats = new(BuildStats)
			got, err := cache.measure(units, opts)
			if err != nil {
				t.Fatal(err)
			}
			if (opts.Stats.candidates.Load() == 0) != warm || got.Map.Scheduler == nil {
				t.Fatalf("speed=%d warm=%t candidates=%d scheduler=%v", level, warm, opts.Stats.candidates.Load(), got.Map.Scheduler)
			}
			if warm {
				compareArtifacts(t, got, cold)
			} else {
				cold = got
			}
		}
	}
}

func TestThreadContention(t *testing.T) {
	out := threadBuild(t, "testdata/threads/contention.c", 3)
	exerciseThreads(t, out, 0, 7)
	exerciseThreads(t, threadBuild(t, "testdata/threads/relock.c", 3), 0, 2)
}

func threadSPFits(m Map, sp int) bool {
	if sp < max(m.RAM, m.StackBase)+m.Stack {
		return true
	}
	for _, slot := range m.Scheduler.Slots[1:] {
		if slot.StackBytes > 0 && sp >= slot.StackBase-1 && sp < slot.StackBase+slot.StackBytes {
			return true
		}
	}
	return false
}

func TestThreadResidentFallback(t *testing.T) {
	// Keep the ordinary stack and XDATA images intact even when the
	// last worker misses the IDATA limit by just one byte.
	s := Scheduler{Slots: []ThreadSlot{{CallBytes: 6, Bytes: 25}, {CallBytes: 8, Bytes: 27}, {CallBytes: 8, Bytes: 27}}}
	if s.placeResident(171, 43) != 171 || s.Resident || s.Slots[1].Bytes != 27 || s.Slots[1].StackBytes != 0 {
		t.Fatal(s)
	}
	if s.placeResident(170, 43) != 256 || !s.Resident || s.Slots[2].StackBase != 213 {
		t.Fatal(s)
	}
}
