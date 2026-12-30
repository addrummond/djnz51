// EFM8SB10F8G. All observations go to internal RAM.
#include <efm8sb1.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <stdatomic.h>

enum { TICK_HZ = 1000 };
const unsigned djnz51_tick_hz = TICK_HZ;
const unsigned djnz51_quantum = __DJNZ51_THREADS == 2 ? 1 : 5;

// Reset clock is the internal 20 MHz low-power oscillator divided by 8.
#define PERIOD (2500000UL / TICK_HZ)
_Static_assert(PERIOD >= 2000 && PERIOD <= 65535, "timer interval out of range");
_Static_assert(PERIOD *TICK_HZ == 2500000UL, "inexact tick frequency");

atomic_uchar token;
volatile unsigned char ticks, exchanges, done;

[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    ++ticks;
    djnz51_scheduler_tick();
}

int worker(void *unused) {
    for (unsigned char i = 0; i < 32; ++i) {
        while (token != 1) {
        }
        ++exchanges;
        token = 0;
    }
    return 42;
}

void main(void) {
    PCA0MD = 0;
    CKCON0 = CKCON0_T2ML__SYSCLK;
    TMR2CN0 = 0;
    TMR2RLL = (unsigned char)(65536UL - PERIOD);
    TMR2RLH = (unsigned char)((65536UL - PERIOD) >> 8);
    TMR2L = TMR2RLL;
    TMR2H = TMR2RLH;
    thrd_t id;
    int result;
    if (thrd_create(&id, worker, 0) != thrd_success)
        for (;;) {
        }
    TMR2CN0_TR2 = 1;
    IE = IE_EA__ENABLED | IE_ET2__ENABLED;
    for (unsigned char i = 0; i < 32; ++i) {
        token = 1;
        while (token) {
        }
    }
    thrd_join(id, &result);
    IE = 0;
    TMR2CN0 = 0;
    done = result;
    for (;;) {
    }
}
