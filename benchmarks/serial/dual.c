// EFM8SB10F8G. Build with -semihosting. UART0 TX on P0.4 only.
// Send the same 18-bit sequence number over both links. The printable
// encoding keeps each record to one newline-triggered C2 flush.
#include <stdint.h>
#include "../common/sb1_clock.h"
#include <stdio.h>

void emit(uint8_t c) {
    SBUF0 = c;
    while (!SCON0_TI) {}
    SCON0_TI = 0;
    putchar(c);
}

void main(void) {
    start_clock();
    P0MDOUT |= P0MDOUT_B4__PUSH_PULL;
    XBR0 = XBR0_URT0E__ENABLED;
    XBR2 = XBR2_XBARE__ENABLED;
    SCON0 = 0x40;
    TMOD = TMOD_T1M__MODE2;
    CKCON0 = CKCON0_T1M__SYSCLK;
    TH1 = TL1 = 0x96;
    TCON_TR1 = 1;

    for (uint32_t i = 0; i < 200000UL; ++i) {
        emit('0' + (i >> 12));
        emit('0' + ((i >> 6) & 63));
        emit('0' + (i & 63));
        emit('\n');
    }
    emit('!');
    emit('\n');
    __halt();
}
