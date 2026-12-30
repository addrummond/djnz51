package mcs51

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/place"
)

// Use runtime indices so every array needs storage. The worker is the only
// writer of changed, and the join orders the subsequent read in main.
func TestThreadTablePlacement(t *testing.T) {
	const src = `#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>
const unsigned djnz51_tick_hz = 1000;
typedef unsigned char byte;
volatile byte index, observed;
[[djnz51::data]] volatile byte done;
byte shared[] = {2,3};
byte escaped[] = {5,7};
byte *refs[] = {&escaped[1], &escaped[0]};
byte worker_only[] = {11,13};
byte changed[] = {17,19};
byte irq_table[] = {23,29};
volatile byte device[] = {31,37};
_Atomic byte counts[] = {41,43};
[[djnz51::xdata]] byte pinned[] = {47,53};
_Thread_local byte local[] = {59,61};

[[djnz51::interrupt(1)]] void tick(void) {
 observed = irq_table[index & 1];
 djnz51_scheduler_tick();
}

int worker(void *arg) {
 byte i = index & 1;
 changed[i] = 1;
 return shared[i] + worker_only[i] + *refs[i] + local[i] + device[i] + counts[i];
}
void main(void) {
 thrd_t t;
 int value;
 IE = 0x82;
 thrd_create(&t, worker, 0);
 thrd_join(t, &value);
 byte i = index & 1;
 observed = irq_table[i] + device[i] + counts[i] + pinned[i] + escaped[i];
 done = value + shared[1-i] + changed[i] + *refs[1-i] + local[1-i];
 for(;;){}
}`
	path := filepath.Join(t.TempDir(), "tables.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out := threadBuild(t, path, 2)
	for _, name := range []string{"shared", "worker_only", "refs"} {
		if _, ok := out.Map.Code[name]; !ok {
			t.Errorf("%s missing from CODE", name)
		}
		if loc, ok := out.Map.Locations[name]; ok {
			t.Errorf("%s still in RAM: %v", name, loc)
		}
	}
	for _, name := range []string{"changed", "escaped", "irq_table", "device", "counts", "pinned", "local", "__thread1.local"} {
		if _, ok := out.Map.Locations[name]; !ok {
			t.Errorf("%s missing from RAM", name)
		}
	}
	if out.Map.Locations["pinned"].Space != place.XDATA {
		t.Error("lost XDATA constraint")
	}
	exerciseThreads(t, out, 431, 2+11+7+59+31+41+3+1+5+61)
}
