#include <stdint.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const uint16_t djnz51_tick_hz = 1000;

volatile uint8_t done, high, ticks;
[[djnz51::interrupt(1)]] void tick(void) {
    ++ticks;
    djnz51_scheduler_tick();
}
[[djnz51::interrupt(3, 1)]] void urgent(void) { ++high; }

[[djnz51::max_depth(5)]]
static int16_t sum(int16_t n) {
    if (!n) {
        thrd_yield();
        return 0;
    }
    return n + sum(n - 1);
}

static int16_t leaf(int16_t *p) {
    int16_t initial = *p;
    thrd_yield();
    if (*p != initial)
        return -100;
    return *p + sum(4);
}
static int16_t inner(int16_t x) { return leaf(&x) + 1; }
static int16_t outer(int16_t x) { return inner(x + 1) + 1; }

int worker(void *p) {
    SFRPAGE = 0x20;
    int16_t r = outer(7);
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
    int16_t r = outer(3);
    thrd_join(t, &result);
    if (SFRPAGE == 0x10)
        done = r + result;
    __halt();
}
