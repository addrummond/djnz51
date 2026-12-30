package mcs51

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestTypeofEvaluation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       uint64
	}{
		{"fixed", "unsigned a[2][3]; unsigned (*p)[3]=a; typeof(*p++) b; typeof(p++) q=p; result=(q-a)*100+sizeof b;", 6},
		{"row", "unsigned a[3][n]; unsigned (*p)[n]=a; typeof(*p++) b,c; n++; result=(p-a)*100+sizeof b+sizeof c;", 112},
		{"pointer", "unsigned a[3][n]; unsigned (*p)[n]=a; typeof_unqual(p++) q=p; result=(q-a)*100+sizeof *q;", 106},
		{"index", "unsigned a[3][n]; unsigned i=0; typedef typeof(a[i++]) Row; Row b,c; result=i*100+sizeof b+sizeof c;", 112},
		{"saved", "unsigned a[n++]; typeof(a) b; result=n*100+sizeof b;", 406},
		{"bound", "typeof(unsigned[n++]) b,c; result=n*100+sizeof b+sizeof c;", 412},
		{"typename", "unsigned a[2][3]; typeof(unsigned (*)[n++]) p=a; result=n*100+sizeof *p;", 406},
		{"size", "unsigned a[3][n]; unsigned (*p)[n]=a; unsigned z=sizeof(typeof(*p++)); result=(p-a)*100+z;", 106},
		{"nested", "unsigned a[3][n]; unsigned (*p)[n]=a; typeof(typeof(*p++)) b; result=(p-a)*100+sizeof b;", 106},
		{"cast", "unsigned a[2][3]; typeof(*(unsigned (*)[n++])a) b; result=n*100+sizeof b;", 406},
		{"outer", "unsigned a[n++]; result=sizeof(typeof(a)[2])+n*100;", 412},
		{"discarded", "unsigned a[2][n]; unsigned (*p)[n]=a; typeof(sizeof(typeof(*p++))) x=7; result=(p-a)*100+x;", 7},
		{"unevaluated", "typeof(n++) x=2; typeof(f()) y=4; result+=n*100+x+y;", 306},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := buildTestImage(t, "volatile unsigned result; unsigned f(void){result=99;return 1;} void main(void){unsigned n=3;"+tc.body+"}")
			m.start()
			m.until("@halt")
			if got := m.read("result"); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// A typed cache wrapper passes an embedded header to an untyped routine.
// The second slot exercises both the byte stride and the payload offset.
func TestTypeofCache(t *testing.T) {
	const src = `
#include <stddef.h>
#include <stdint.h>
#include <stdatomic.h>
#include <string.h>
#define TYPEOF typeof
typedef struct { _Atomic(uint64_t) uid; _Atomic int32_t refs; } Header;
typedef struct { Header header; uint16_t payload; } Slot;
Slot slots[2];
volatile unsigned result;
Header *put(Header *base, size_t stride, size_t offset, void *src,
            size_t size, uint64_t id, void (*cleanup)(Header *)) {
    Header *h = (Header *)((char *)base + stride);
    int32_t expected = 0;
    if (!atomic_compare_exchange_strong(&h->refs, &expected, 1)) return NULL;
    if (atomic_load(&h->uid) && cleanup) cleanup(h);
    memcpy((char *)h + offset, src, size);
    atomic_store(&h->uid, id);
    return h;
}
#define PUT(a, src, id) ((TYPEOF((a)[0]) *)put(&(a)[0].header, sizeof((a)[0]), \
    offsetof(TYPEOF((a)[0]), payload), (void *)(src), sizeof((a)[0].payload), id, NULL))
void main(void) {
    uint16_t value = 0x1234;
    Slot *s = PUT(slots, &value, 0x100000001ULL);
    if (!s || s != &slots[1]) return;
    if (PUT(slots, &value, 2)) return;
    if (atomic_load(&slots[1].header.uid) == 0x100000001ULL) result = s->payload;
}
`
	path := filepath.Join(t.TempDir(), "cache.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	pp, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := buildTestImage(t, string(pp))
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 0x1234 {
		t.Fatalf("payload %#x", got)
	}
}
