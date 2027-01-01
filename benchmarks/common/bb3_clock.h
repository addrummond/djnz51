#ifndef BB3_CLOCK_H
#define BB3_CLOCK_H

#include <efm8bb3.h>
#define SYSCLK_HZ 49000000UL

static void start_clock(void) {
    WDTCN = 0xde;
    WDTCN = 0xad;
    CLKSEL = 0;
    CLKSEL = 0;
    while (!(CLKSEL & 0x80)) {}
    SFRPAGE = 0x10;
    PFE0CN = 0x10;
    SFRPAGE = 0;
    CLKSEL = 3;
    CLKSEL = 3;
    while (!(CLKSEL & 0x80)) {}
}

#endif
