// EFM8SB1 or SLSTK2022A. UART0 TX on P0.4 at 115200 baud, or pin-free C2 semihosting.
// Main computes e and the worker computes pi. Timer 2 preempts either
// thread, and a writer can block on the console mutex.
//
// From the repository root, choose the command for your board.
// EFM8SB1
//   ./djnz51 -target efm8sb10f8g -threads 2 -html -o digits.hex benchmarks/threads/digits.c
// SLSTK2022A
//   ./djnz51 -target efm8bb31f64g -threads 2 -html -o digits.hex benchmarks/threads/digits.c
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
#include <stdatomic.h>
#include <stdio.h>

const unsigned djnz51_tick_hz = 5000;
const unsigned djnz51_quantum = 1;

atomic_bool pi_ready;
mtx_t console;
_Thread_local char digits[16];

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

// Use all four float24_t operations in both threads so a timer interrupt
// can preempt any of the arithmetic routines, even with a whole-number carry.
// Each quotient is below 10. With divisors up to 113 a nonintegral
// quotient is at least 1/113 from the next integer, well over one ulp.
void divide(unsigned char divisor, float24_t carry) {
    for (unsigned char j = 0; j < sizeof digits; ++j) {
        float24_t n = carry * 10 + digits[j];
        unsigned char q = n / divisor;
        digits[j] = q;
        carry = n - (float24_t)q * divisor;
    }
}

// e = 1 + (1 + (1 + (1 + ...)/3)/2)/1.
void calculate_e(void) {
    for (unsigned char j = 0; j < sizeof digits; ++j)
        digits[j] = 0;
    for (unsigned char i = 18; i; --i) {
        divide(i, 0);
        digits[0] += 1;
    }
}

// pi = 2 + (1/3)(2 + (2/5)(2 + ...)).
void calculate_pi(void) {
    for (unsigned char j = 0; j < sizeof digits; ++j)
        digits[j] = 0;
    for (unsigned char i = 56; i; --i) {
        // Multiply by i, passing any leading carry into the division.
        float24_t carry = 0;
        for (unsigned char j = sizeof digits; j; ) {
            float24_t n = (float24_t)digits[--j] * i + carry;
            carry = (unsigned char)(n / 10);
            digits[j] = n - carry * 10;
        }
        divide(2 * i + 1, carry);
        digits[0] += 2;
    }
}

void print_result(const char *name) {
    static _Thread_local unsigned char seq;
    // Convert the integer digit and twelve fractional places to ASCII.
    for (unsigned char j = 0; j <= 12; ++j)
        digits[j] += '0';
    digits[13] = 0;

    // Mark a contended line with a star and let the other writer finish.
    unsigned char separator = ' ';
    if (mtx_trylock(&console) == thrd_busy) {
        separator = '*';
        mtx_lock(&console);
    }
    printf("%s%d%c%c.%s\r\n", name, seq, separator, digits[0], &digits[1]);
    mtx_unlock(&console);
    if (++seq == 10) seq = 0;
}

int pi_thread(void *arg) {
    for (;;) {
        calculate_pi();
        pi_ready = true;
        print_result("pi");
    }
}

void main(void) {
    start_peripherals();
    if (mtx_init(&console, mtx_plain) != thrd_success)
        for (;;) {}

    thrd_t t;
    if (thrd_create(&t, pi_thread, 0) != thrd_success)
        for (;;) {}
    start_tick_timer();

    for (;;) {
        calculate_e();
        // Let both threads contend for the console on the first round.
        while (!pi_ready) {}
        print_result("e");
    }
}
