// EFM8SB1, reset clock, internal timers only. No cooperative switches
// in the ring. A complete round requires three different live contexts.
#include <efm8sb1.h>
#include <stdatomic.h>
#include <threads.h>
#include <djnz51/threads.h>

#ifdef PERIOD
const unsigned djnz51_tick_hz = 2500000UL / PERIOD;
#else
const unsigned djnz51_tick_hz = 2170; // Nominal rate with jitter.
#endif

#ifndef ROUNDS
#define ROUNDS 333334UL
#endif

atomic_uchar turn;
[[djnz51::data]] volatile unsigned char done, guard, nested, inside, jitter;
[[djnz51::data]] volatile unsigned long rounds, ticks;
[[djnz51::data]] volatile unsigned sums[3];

[[djnz51::interrupt(TIMER0_VECTOR, 1)]] void urgent(void) {
    if (inside)
        nested = 1;
}
[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    inside = 1;
    ++ticks;
#ifndef PERIOD
    jitter = (unsigned char)(5 * jitter + 1);
    TMR2RLL = jitter;
#endif
    djnz51_scheduler_tick();
    inside = 0;
}

static int ring(unsigned char id) {
    unsigned sum = 0;
    unsigned char next = id == 2 ? 0 : id + 1;
    for (unsigned long i = 0; i < ROUNDS; ++i) {
        while (turn != id) {
        }
        sum += (unsigned)i + id;
        if (!id)
            ++rounds;
        turn = next;
    }
    sums[id] = sum;
    return id;
}
static int deep(unsigned char id) {
    volatile unsigned sentinel = 0xa55a;
    int r = ring(id);
    return sentinel == 0xa55a ? r : 99;
}
int worker(void *arg) {
    if (thrd_current() == 1)
        return deep(1);
    return ring(2);
}
void main(void) {
    PCA0MD = 0;
    thrd_t a, b;
    int x, y;
    guard = 0xa5;
    // Upper IDATA sentinel. Check the linked map before running this probe.
    __asm__("MOV R0, #0xfe\nMOV @R0, #0x5a" ::: "r0");
    if (thrd_create(&a, worker, 0) || thrd_create(&b, worker, 0))
        for (;;) {
        }
    TMOD = 2;
    TH0 = TL0 = 13;
    IP = 2;
    CKCON0 = 0x10;
    TMR2CN0 = 0;
#ifdef PERIOD
    TMR2H = TMR2RLH = (65536UL - PERIOD) >> 8;
    TMR2L = TMR2RLL = (65536UL - PERIOD) & 255;
#else
    TMR2H = TMR2RLH = 0xfb;
    TMR2L = TMR2RLL = 128;
    TCON_TR0 = 1;
#endif
    TMR2CN0_TR2 = 1;
    IE = 0xa2;
    ring(0);
    thrd_join(a, &x);
    thrd_join(b, &y);
    IE = 0;
    TCON_TR0 = 0;
    TMR2CN0 = 0;
    done = (x == 1 && y == 2 && guard == 0xa5) ? 42 : 99;
    for (;;) {
    }
}
