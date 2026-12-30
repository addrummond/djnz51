#ifndef BOARD_DETAIL_EFM8SB1_H
#define BOARD_DETAIL_EFM8SB1_H
#include <stdint.h>

#ifdef __DJNZ51__
#include <device.h>
#define BOARD_UART_ROUTE XBR0_URT0E__ENABLED
#define BOARD_SMB_ROUTE XBR0_SMB0E__ENABLED
#else
#define BOARD_UART_ROUTE 1
#define BOARD_SMB_ROUTE 4
#endif
#define PACKAGE_QFN20 20

/* Datasheet table 6.1, in crossbar order. P1.4 is unbonded.
   Pads 3, 4, 5, 6 and 12 are reserved for power, reset and debug. */
static inline uint8_t board_pad(uint8_t bit) {
    static const uint8_t pads[] = {2,1,20,19,18,17,16,15,14,13,11,10,0,9,8,7};
    return pads[bit];
}
#endif
