#include <threads.h>
#include <djnz51/threads.h>
#include <device.h>

const unsigned djnz51_tick_hz = 1000;
[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
[[djnz51::data]] volatile unsigned char done;
_Thread_local unsigned tag;

int worker(void *arg) {
    unsigned *values = arg;
    unsigned id = thrd_current();
    tag = 100 * id;
    volatile unsigned long saved = 70000UL + id;
    thrd_yield();
    values[id] = saved - 70000UL + tag;
    return id;
}

void main(void) {
    unsigned values[__DJNZ51_THREADS];
    values[0] = 1234;
    IE = 0x82;
    for (unsigned char j = 1; j < __DJNZ51_THREADS; ++j) {
        thrd_t t;
        if (thrd_create(&t, worker, values) || t != j)
            done = 1;
    }
    for (unsigned char j = 1; j < __DJNZ51_THREADS; ++j) {
        int result;
        if (thrd_join(j, &result) || result != j || values[j] != 101 * j)
            done = 2;
    }
    done = values[0] == 1234 ? 42 : 3;
    for (;;) {}
}
