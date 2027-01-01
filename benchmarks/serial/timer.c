#include "../common/sb1_clock.h"

#ifndef SERIAL_DIRECT
#include <djnz51.h>
#include <board/timer.h>
#endif

static void start_timer1(void) {
#ifndef SERIAL_DIRECT
    uint16_t plan = timer1_plan(SYSCLK_HZ, 4000UL, 5000UL);
    djnz51_consteval_assert(plan != 0);
    uint8_t clock = timer1_clock(plan);
    uint8_t reload = timer1_reload(plan);
#endif

    IE_ET1 = false;
    TCON_TR1 = false;
    TMOD = (TMOD & 0x0f) | TMOD_T1M__MODE2;
#ifdef SERIAL_DIRECT
    CKCON0 = (CKCON0 & (uint8_t)~(CKCON0_T1M__BMASK | CKCON0_SCA__BMASK)) |
             CKCON0_SCA__SYSCLK_DIV_48;
    TH1 = 0x80;
    TL1 = 0x80;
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
}

void main(void) {
    start_clock();
    P0_0 = false;
    P0MDOUT |= P0MDOUT_B0__PUSH_PULL;
    XBR2 = XBR2_XBARE__ENABLED;
    start_timer1();

    while (true) {
        while (!TCON_TF1) {}
        TCON_TF1 = false;
        P0_0 = !P0_0;
    }
}
