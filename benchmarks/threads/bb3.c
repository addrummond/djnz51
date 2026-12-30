// SLSTK2022A, 49 MHz. Each token transfer requires timer preemption.
#include <efm8bb3.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <stdatomic.h>

#define N __DJNZ51_THREADS
#ifndef ROUNDS
#define ROUNDS 50000
#endif
#ifndef HZ
#define HZ 10000
#endif
#define RELOAD (65536UL - 49000000UL / HZ)
_Static_assert(ROUNDS > 0 && ROUNDS <= 65535, "16-bit loop counter");
_Static_assert(RELOAD < 65536UL && (RELOAD & 255) >= 16 && (RELOAD & 255) <= 240,
               "jitter must stay within the reload low byte");
const unsigned djnz51_tick_hz = HZ;

// Allow a pending higher priority interrupt to enter before clearing depth.
#define WINDOW() __asm__("NOP\nNOP\nNOP\nNOP")

atomic_uchar turn;
[[djnz51::data]] volatile unsigned char done, depth, nested, jitter;
[[djnz51::data]] volatile unsigned long ticks;
volatile unsigned sums[N];

[[djnz51::interrupt(UART0_VECTOR, 3)]] void top(void) {
    SCON0_TI = 0;
    if (depth == 3)
        nested = 1;
}
[[djnz51::interrupt(TIMER1_VECTOR, 2)]] void high(void) {
    if (depth == 2) {
        depth = 3;
        SCON0_TI = 1;
        WINDOW();
        depth = 2;
    }
}
[[djnz51::interrupt(TIMER0_VECTOR, 1)]] void urgent(void) {
    if (depth == 1) {
        depth = 2;
        TCON_TF1 = 1;
        WINDOW();
        depth = 1;
    }
}
[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0 &= 0x7f;
    ++ticks;
    jitter = 5 * jitter + 1;
    TMR2RLL = (unsigned char)RELOAD + (jitter & 31) - 16;
    // Force a chain of four interrupt levels. Timer 0 also runs freely
    // so it can interrupt context copies outside this window.
    depth = 1;
    TCON_TF0 = 1;
    WINDOW();
    depth = 0;
    djnz51_scheduler_tick();
}

static void ring(unsigned char id) {
    unsigned sum = 0;
    unsigned char next = id + 1 == N ? 0 : id + 1;
    unsigned char page = (id & 3) << 4;
    SFRPAGE = page;
    for (unsigned i = 0; i < ROUNDS; ++i) {
        while (turn != id) {}
        if (SFRPAGE != page)
            done = 99;
        sum += i + id;
        turn = next;
    }
    sums[id] = sum;
    SFRPAGE = 0;
}

static int worker(void *p) {
    ring(thrd_current());
    return 42;
}

void main(void) {
    WDTCN = 0xde;
    WDTCN = 0xad;
    CLKSEL = 0;
    CLKSEL = 0;
    while (!(CLKSEL & 0x80)) {}
    SFRPAGE = 0x10;
    PFE0CN = 0x10;
    IPH = 0x18;
    SFRPAGE = 0;
    CLKSEL = 3;
    CLKSEL = 3;
    while (!(CLKSEL & 0x80)) {}

    thrd_t t;
    for (unsigned char i = 1; i < N; ++i) {
        if (thrd_create(&t, worker, 0) || t != i) {
            done = 98;
            for (;;) {}
        }
    }
    IP = 0x12;
    TMOD = 2;
    TH0 = TL0 = 13;
    CKCON0 = 0x10;
    TMR2H = TMR2RLH = RELOAD >> 8;
    TMR2L = TMR2RLL = (unsigned char)RELOAD;
    TMR2CN0 = 4;
    TCON_TR0 = 1;
    IE = 0xba;
    ring(0);
    for (unsigned char i = 1; i < N; ++i) {
        int result;
        if (thrd_join(i, &result) || result != 42)
            done = 97;
    }
    IE = 0;
    if (!done)
        done = nested ? 42 : 96;
    for (;;) {}
}
