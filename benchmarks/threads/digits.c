// EFM8SB1 or SLSTK2022A. UART0 TX on P0.4 at 115200 baud, or pin-free C2 semihosting.
// Main computes e and the worker computes pi under Timer 2 preemption.
// Each prints one more decimal place per line and waits if its next line
// would put it more than two places ahead. The last writer prints Done.
// Both threads exit after PLACES decimal places (default 12, range 1 to 12).
//
// From the repository root, choose the command for your board.
// EFM8SB1
//   djnz51 -target efm8sb10f8g -max-threads 2 -html -o digits.hex benchmarks/threads/digits.c
// SLSTK2022A
//   djnz51 -target efm8bb31f64g -max-threads 2 -html -o digits.hex benchmarks/threads/digits.c
//
// For C2 semihosting instead of UART0, add -semihosting before -html.
// Open digits.hex.html in a browser to run the simulator. See docs/threads.md.
#if !defined(__EFM8BB3__) && !defined(__EFM8SB1__)
#error digits.c requires an EFM8SB1 or EFM8BB3 target
#elif defined(__EFM8BB3__)
#include "bb3_clock.h"
#elif defined(__EFM8SB1__)
#include "../serial/clock.h"
#endif
#include <float24.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <stdio.h>

const unsigned djnz51_tick_hz = 5000;
const unsigned djnz51_quantum = 1;

#ifndef PLACES
#define PLACES 12
#endif
#if PLACES < 1 || PLACES > 12
#error PLACES must be between 1 and 12
#endif

mtx_t console;
cnd_t progress;
unsigned char printed[2];
_Thread_local unsigned char term[17];
_Thread_local char sum[17];

inline void start_peripherals(void) {
    start_clock();
#ifdef __DJNZ51_SEMIHOSTING
    CKCON0 = 0x10; // Timer 2 uses SYSCLK.
#elif defined(__EFM8BB3__)
    P0MDOUT |= 0x10;
    P2_2 = 1;
    P2MDOUT |= 4; // VCOM enable
    XBR0 = 1;
    XBR2 = 0x40;
    SCON0 = 0x40;
    TMOD = 0x20;
    CKCON0 = 0x18;
    TH1 = TL1 = 256 - 213; // UART0 baud = SYSCLK / (2 * 213)
    TCON_TR1 = 1;
#elif defined(__EFM8SB1__)
    // UART0 TX only. Timer 1 divides the 24.5 MHz clock by 106,
    // then UART0 divides by two for approximately 115200 baud.
    P0MDOUT |= P0MDOUT_B4__PUSH_PULL;
    XBR0 = XBR0_URT0E__ENABLED;
    XBR2 = XBR2_XBARE__ENABLED;
    SCON0 = 0x40;
    TMOD = TMOD_T1M__MODE2;
    CKCON0 = CKCON0_T1M__SYSCLK | 0x10; // Both timers use SYSCLK.
    TH1 = TL1 = 0x96;
    TCON_TR1 = 1;
#endif
}

inline void start_tick_timer(void) {
    const unsigned reload = 65536UL - SYSCLK_HZ / djnz51_tick_hz;
    TMR2H = TMR2RLH = reload >> 8;
    TMR2L = TMR2RLL = reload & 255;
#ifdef __EFM8BB3__
    TMR2CN0 = 4;
#elif defined(__EFM8SB1__)
    TMR2CN0_TR2 = 1;
#endif
    IE = 0xa0; // Enable Timer 2 interrupts and global interrupts.
}

inline void clear_tick_flag(void) {
#ifdef __EFM8BB3__
    TMR2CN0 &= 0x7f;
#elif defined(__EFM8SB1__)
    TMR2CN0_TF2H = 0;
#endif
}

// Each Timer 2 overflow supplies one scheduler tick. Clear the interrupt
// flag before the scheduler can switch to the other thread.
[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    clear_tick_flag();
    djnz51_scheduler_tick();
}

#ifndef __DJNZ51_SEMIHOSTING
// stdio calls this hook for each output byte.
[[djnz51::putchar]] int uart_tx(int ch) {
    SBUF0 = ch;
    while (!SCON0_TI) {}
    SCON0_TI = 0;
    return (unsigned char)ch;
}
#endif

// Both threads use all four float24_t operations under preemption.
// The largest divisor is 99. All integer intermediates are exact and
// nonintegral quotients are at least 1/99 away from an integer.
void divide(unsigned char divisor, float24_t carry) {
    for (unsigned char j = 0; j < sizeof term; ++j) {
        float24_t n = carry * 10 + term[j];
        unsigned char q = n / divisor;
        term[j] = q;
        carry = n - (float24_t)q * divisor;
    }
}

void start_series(unsigned char first) {
    for (unsigned char j = 0; j < sizeof term; ++j) {
        term[j] = 0;
        sum[j] = '0';
    }
    term[0] = first;
    sum[0] += first;
}

void add_term(void) {
    unsigned char carry = 0;
    for (unsigned char j = sizeof term; j; ) {
        --j;
        unsigned char n = sum[j] + term[j] + carry;
        carry = n > '9';
        if (carry) n -= 10;
        sum[j] = n;
    }
}

void print_result(const char *name, unsigned char places) {
    char saved = sum[places + 1];
    sum[places + 1] = 0;
    mtx_lock(&console);
    // Slots 0 and 1 share the console mutex and both progress counters.
    unsigned char self = thrd_current();
    while (places > printed[1 - self] + 2)
        cnd_wait(&progress, &console);
    printf("%s %c.%s\r\n", name, sum[0], &sum[1]);
    printed[self] = places;
    if (places == PLACES && printed[1 - self] == PLACES)
        puts("Done.\r");
    cnd_signal(&progress);
    mtx_unlock(&console);
    sum[places + 1] = saved;
}

// e = 1 + 1/1! + 1/2! + ... . At p places include through 1/(p+6)!.
void calculate_e(void) {
    start_series(1);
    for (unsigned char i = 1; i <= PLACES + 6; ++i) {
        divide(i, 0);
        add_term();
        if (i > 6) print_result("e ", i - 6);
    }
}

// Start at 2 and multiply each term by i/(2i+1). Each term is less
// than half its predecessor. Include 1 + 4p steps for p places.
void calculate_pi(void) {
    start_series(2);
    for (unsigned char i = 1; i <= 4 * PLACES + 1; ++i) {
        float24_t carry = 0;
        for (unsigned char j = sizeof term; j; ) {
            float24_t n = (float24_t)term[--j] * i + carry;
            carry = (unsigned char)(n / 10);
            term[j] = n - carry * 10;
        }
        divide(2 * i + 1, carry);
        add_term();
        if (i > 1 && i % 4 == 1) print_result("pi", i / 4);
    }
}

int pi_thread(void *arg) {
    calculate_pi();
    return 0;
}

_Noreturn void startup_error(const char *message) {
    puts(message);
    for (;;) {}
}

void main(void) {
    start_peripherals();
    if (mtx_init(&console, mtx_plain) != thrd_success)
        startup_error("mtx_init failed");

    if (cnd_init(&progress) != thrd_success)
        startup_error("cnd_init failed");
    thrd_t t;
    if (thrd_create(&t, pi_thread, 0) != thrd_success)
        startup_error("thrd_create failed");
    start_tick_timer();

    calculate_e();
    // The last thread to exit loops forever with interrupts masked.
    thrd_exit(0);
}
