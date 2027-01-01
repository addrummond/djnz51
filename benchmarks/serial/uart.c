#include "../common/sb1_clock.h"

#ifndef SERIAL_DIRECT
#include <djnz51.h>
#include <board/serial.h>
#endif

static void start_uart0(void) {
#ifndef SERIAL_DIRECT
    uint16_t plan = uart0_plan(SYSCLK_HZ, 115200UL, 5000UL);
    djnz51_consteval_assert(plan != 0);
    uint8_t clock = timer1_clock(plan);
    uint8_t reload = timer1_reload(plan);
#endif

    P0_4 = true;
    P0_5 = true;
    P0MDOUT |= P0MDOUT_B4__PUSH_PULL;
    XBR0 = XBR0_URT0E__ENABLED;
    XBR2 = XBR2_XBARE__ENABLED;

    IE_ET1 = false;
    IE_ES0 = false;
    SCON0 = 0x40; /* 8-bit mode, receiver off, reserved bit 6 set. */
    TCON_TR1 = false;
    TMOD = (TMOD & 0x0f) | TMOD_T1M__MODE2;
#ifdef SERIAL_DIRECT
    CKCON0 |= CKCON0_T1M__SYSCLK;
    TH1 = 0x96;
    TL1 = 0x96;
#else
    if (clock == CKCON0_T1M__SYSCLK)
        CKCON0 |= CKCON0_T1M__SYSCLK;
    else
        CKCON0 = (CKCON0 & (uint8_t)~(CKCON0_T1M__BMASK | CKCON0_SCA__BMASK)) | clock;
    TH1 = reload;
    TL1 = reload;
#endif
    TCON_TF1 = false;
    TCON_TR1 = true;

    SCON0_REN = true;
}

void main(void) {
    start_clock();
    start_uart0();

    while (true) {
        SBUF0 = 0x55;
        while (!SCON0_TI) {}
        SCON0_TI = false;
    }
}
