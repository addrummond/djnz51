#ifndef BOARD_SERIAL_H
#define BOARD_SERIAL_H
#include <board/timer.h>

static inline uint16_t uart0_plan(uint32_t sysclk_hz, uint32_t baud,
                                  uint32_t max_error_ppm) {
    if (baud > sysclk_hz / 2)
        return 0;
    return timer1_plan(sysclk_hz, baud * 2, max_error_ppm);
}
#endif
