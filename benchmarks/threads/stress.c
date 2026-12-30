// EFM8SB1 reset clock, internal Timer 2. Inspect completion through C2.
#include <efm8sb1.h>
#include <stdatomic.h>
#include <threads.h>
#include <djnz51/threads.h>
#ifndef PERIOD
#define PERIOD 2500
#endif
const unsigned djnz51_tick_hz = 2500000UL / PERIOD;
#ifndef COUNT
#define COUNT 4096
#endif
[[djnz51::data]] volatile unsigned char done;
[[djnz51::data]] volatile unsigned ticks, progress;
[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    ++ticks;
    djnz51_scheduler_tick();
}
#ifdef LIFECYCLE
static atomic_uint exits;
static thread_local unsigned seed = 41;
static int worker(void *p) {
    ++seed;
    thrd_yield();
    if (seed == 42)
        ++exits;
    return seed;
}
static int run(void) {
    for (unsigned i = 0; i < COUNT; ++i) {
        thrd_t t;
        int r;
        while ((r = thrd_create(&t, worker, 0)) == thrd_nomem)
            thrd_yield();
        if (r)
            return 1;
        if (i & 1) {
            if (thrd_join(t, &r) || r != 42)
                return 2;
        } else if (thrd_detach(t))
            return 3;
        ++progress;
    }
    return exits == COUNT ? 42 : 4;
}
#else
static mtx_t m;
static cnd_t changed;
static unsigned item;
static int worker(void *p) {
    for (unsigned i = 1; i <= COUNT; ++i) {
        mtx_lock(&m);
        while (item)
            cnd_wait(&changed, &m);
        item = i;
        cnd_signal(&changed);
        mtx_unlock(&m);
    }
    return 42;
}
static int run(void) {
    thrd_t t;
    int r;
    if (mtx_init(&m, mtx_plain) || cnd_init(&changed) || thrd_create(&t, worker, 0))
        return 1;
    for (unsigned i = 1; i <= COUNT; ++i) {
        mtx_lock(&m);
        while (!item)
            cnd_wait(&changed, &m);
        if (item != i)
            return 2;
        ++progress;
        item = 0;
        cnd_signal(&changed);
        mtx_unlock(&m);
    }
    if (thrd_join(t, &r))
        return 3;
    return r;
}
#endif
void main(void) {
    PCA0MD = 0;
    CKCON0 = 0x10;
    TMR2CN0 = 0;
    TMR2H = TMR2RLH = (65536UL - PERIOD) >> 8;
    TMR2L = TMR2RLL = (65536UL - PERIOD) & 255;
    TMR2CN0_TR2 = 1;
    IE = 0xa0;
    int r = run();
    IE = 0;
    TMR2CN0 = 0;
    done = r;
    for (;;) {
    }
}
