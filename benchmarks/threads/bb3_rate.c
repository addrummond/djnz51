// SLSTK2022A. Count foreground work over one nominal second of Timer 2 ticks.
#include <stdint.h>
#include "../common/bb3_clock.h"
#include <threads.h>
#include <djnz51/threads.h>

#ifndef HZ
#define HZ 5000
#endif
#define RELOAD (65536UL - SYSCLK_HZ / HZ)
_Static_assert(__DJNZ51_THREADS == 2 && RELOAD < 65536UL, "two slots, 16-bit timer");
const uint16_t djnz51_tick_hz = HZ;

[[djnz51::data]] volatile uint32_t a, b;
[[djnz51::data]] volatile uint16_t left;
[[djnz51::data]] volatile uint8_t done, go;

[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0 &= 0x7f;
    if (!--left)
        go = 0;
    if (go)
        djnz51_scheduler_tick();
}

int worker(void *p) {
    while (go)
        ++b;
    return 0;
}

void main(void) {
    start_clock();

    thrd_t t;
    if (thrd_create(&t, worker, 0))
        __halt();
    left = HZ;
    go = 1;
    CKCON0 = 0x10;
    TMR2H = TMR2RLH = RELOAD >> 8;
    TMR2L = TMR2RLL = (uint8_t)RELOAD;
    TMR2CN0 = 4;
    IE = 0xa0;
    while (go)
        ++a;
    thrd_join(t, 0);
    IE = 0;
    done = 42;
    __halt();
}
