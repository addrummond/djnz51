// EFM8BB31F64G on SLSTK2022A, onboard VCOM at 115200 8N1.
#include <efm8bb3.h>
#ifdef __DJNZ51_SEMIHOSTING
#include <stdio.h>
#endif

static void show(const char *name) {
    while (*name) {
#ifdef __DJNZ51_SEMIHOSTING
        putchar(*name);
#endif
        SBUF0 = *name++;
        while (!SCON0_TI) {}
        SCON0_TI = false;
    }

    // Timer 0 counts SYSCLK/12. Twenty periods of 51042 ticks take 0.5 s.
    for (uint8_t i = 0; i < 20; ++i) {
        TH0 = (65536UL - 51042) >> 8;
        TL0 = (uint8_t)(65536UL - 51042);
        TCON_TF0 = false;
        TCON_TR0 = true;
        while (!TCON_TF0) {}
        TCON_TR0 = false;
    }
}

void main(void) {
    WDTCN = 0xde;
    WDTCN = 0xad;
    CLKSEL = 0; // HFOSC0, 24.5 MHz
    CLKSEL = 0;
    while (!(CLKSEL & 0x80)) {}

    P1MDOUT |= 0x70; // Active-low RGB LED
    P2_2 = true;
    P2MDOUT |= 0x04; // VCOM enable
    P0MDOUT |= 0x10; // TX on P0.4
    XBR0 = 0x01;
    XBR2 = 0x40;
    SCON0 = 0x40;
    TMOD = 0x21;
    CKCON0 = 0x08;
    TH1 = TL1 = 256 - 106; // UART0 baud = SYSCLK / (2 * 106)
    TCON_TR1 = true;

    for (;;) {
        P1_6 = false;
        show("red\r\n");
        P1_6 = true;
        P1_4 = false;
        show("green\r\n");
        P1_4 = true;
        P1_5 = false;
        show("blue\r\n");
        P1_5 = true;
    }
}
