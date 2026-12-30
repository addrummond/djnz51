#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
[[djnz51::data]] volatile unsigned char done;
_Thread_local unsigned tag;

// Both the caller and the callee have live values across a switch.
static unsigned step(unsigned n, unsigned seed) {
    unsigned saved = n ^ seed;
    thrd_yield();
    return (saved * 13u + seed) ^ (n >> 3);
}

static unsigned mix(unsigned seed) {
    unsigned n = seed;
    for (unsigned char j = 0; j < 12; ++j)
        n = step(n, seed + j);
    return n;
}

static int run(unsigned seed) {
    tag = seed;
    unsigned n = mix(seed);
    return tag == seed ? n : 0;
}

int worker(void *arg) {
    return run(thrd_current() == 1 ? 21 : 37);
}

void main(void) {
    thrd_t a, b;
    int x, y;
    thrd_create(&a, worker, 0);
    thrd_create(&b, worker, 0);
    IE = 0x82;
    unsigned result = run(9);
    thrd_join(a, &x);
    thrd_join(b, &y);
    done = result == 10260u && (unsigned)x == 9946u &&
           (unsigned)y == 12021u ? 42 : 1;
    for (;;) {}
}
