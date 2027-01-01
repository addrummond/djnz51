#ifndef SB1_CLOCK_H
#define SB1_CLOCK_H

#include <efm8sb1.h>

#define SYSCLK_HZ 24500000UL

static void start_clock(void) {
    SFRPAGE = 0;
    PCA0MD &= (uint8_t)~PCA0MD_WDTE__BMASK;
    REG0CN = REG0CN_OSCBIAS__ENABLED;
    HFO0CN |= HFO0CN_IOSCEN__ENABLED;
    while (!(HFO0CN & HFO0CN_IFRDY__BMASK)) {}
    FLSCL = FLSCL_BYPASS__SYSCLK;
    CLKSEL = CLKSEL_CLKDIV__SYSCLK_DIV_1 | CLKSEL_CLKSL__HFOSC;
    while (!(CLKSEL & CLKSEL_CLKRDY__BMASK)) {}
}

#endif
