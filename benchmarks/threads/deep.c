#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

volatile unsigned char done, high, ticks;
[[djnz51::interrupt(1)]] void tick(void) {
    ++ticks;
    djnz51_scheduler_tick();
}
[[djnz51::interrupt(3, 1)]] void urgent(void) { ++high; }

[[djnz51::max_depth(5)]]
static int sum(int n) {
    if (!n) {
        thrd_yield();
        return 0;
    }
    return n + sum(n - 1);
}

static int leaf(int *p) {
    int initial = *p;
    thrd_yield();
    if (*p != initial)
        return -100;
    return *p + sum(4);
}
static int inner(int x) { return leaf(&x) + 1; }
static int outer(int x) { return inner(x + 1) + 1; }

int worker(void *p) {
    SFRPAGE = 0x20;
    int r = outer(7);
    if (SFRPAGE != 0x20)
        return -90;
    return r;
}

void main(void) {
    thrd_t t;
    int result;
    IP = 8;
    IE = 0x8a;
    SFRPAGE = 0x10;
    thrd_create(&t, worker, 0);
    int r = outer(3);
    thrd_join(t, &result);
    if (SFRPAGE == 0x10)
        done = r + result;
    for (;;) {
    }
}
