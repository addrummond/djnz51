#ifndef BOARD_TIMER_H
#define BOARD_TIMER_H

#include <board/detail/target.h>
#include <device.h>

/* Zero denotes an invalid plan. A valid plan encodes CKCON0 and TH1. */
static inline uint16_t timer1_plan(uint32_t sysclk_hz, uint32_t rate_hz,
                                   uint32_t max_error_ppm) {
    if (sysclk_hz == 0 || sysclk_hz > 25000000UL ||
        rate_hz == 0 || rate_hz > sysclk_hz || max_error_ppm > 1000000UL)
        return 0;

    const uint32_t ideal_divisor = sysclk_hz / rate_hz;
    if (ideal_divisor > 48u * 256u ||
        (ideal_divisor == 48u * 256u && sysclk_hz % rate_hz != 0))
        return 0;

    uint16_t plan = 0;
    uint16_t best_divisor = 0;
    uint32_t best_error = 0;
    for (uint8_t source = 0; source < 4; ++source) {
        uint8_t prescale = 1;
        uint8_t clock = CKCON0_T1M__SYSCLK;
        if (source == 1) {
            prescale = 4;
            clock = CKCON0_SCA__SYSCLK_DIV_4;
        } else if (source == 2) {
            prescale = 12;
            clock = CKCON0_SCA__SYSCLK_DIV_12;
        } else if (source == 3) {
            prescale = 48;
            clock = CKCON0_SCA__SYSCLK_DIV_48;
        }

        /* Frequency is monotonic in ticks. Check both neighbors of the
           ideal period, clipping to the range of the reload byte. */
        uint32_t ticks = ideal_divisor / prescale;
        uint32_t last = ticks + 1;
        if (ticks < 1)
            ticks = 1;
        if (ticks > 256)
            ticks = 256;
        if (last > 256)
            last = 256;

        for (; ticks <= last; ++ticks) {
            const uint16_t divisor = (uint16_t)(prescale * ticks);
            const uint32_t scaled_rate = rate_hz * divisor;
            uint32_t error;
            if (sysclk_hz >= scaled_rate)
                error = sysclk_hz - scaled_rate;
            else
                error = scaled_rate - sysclk_hz;
            /* rate_hz * divisor is at most 25 MHz * 48 for these
               neighbors. Comparing error/divisor needs wider products. */
            if (!plan || (uint64_t)error * best_divisor < (uint64_t)best_error * divisor) {
                plan = 0x8000u | ((uint16_t)clock << 8) | (uint16_t)(256 - ticks);
                best_divisor = divisor;
                best_error = error;
            }
        }
    }

    if ((uint64_t)best_error * 1000000UL > (uint64_t)rate_hz * best_divisor * max_error_ppm)
        return 0;
    return plan;
}


static inline uint8_t timer1_clock(uint16_t plan) {
    return (uint8_t)(plan >> 8) & (CKCON0_T1M__BMASK | CKCON0_SCA__BMASK);
}

static inline uint8_t timer1_reload(uint16_t plan) {
    return (uint8_t)plan;
}

/* Stop before changing the reload. Preserve flags and the incoming run
   bit on the final read-modify-write. */
static inline void timer2_restart(uint16_t reload) {
    const uint8_t saved = TMR2CN0 & TMR2CN0_TR2__BMASK;
    TMR2CN0 &= ~TMR2CN0_TR2__BMASK;
    TMR2RLH = reload >> 8;
    TMR2RLL = (uint8_t)reload;
    TMR2CN0 |= TMR2CN0_TR2__BMASK;
    TMR2CN0 |= saved;
}

static inline void timer3_restart(void) {
    const uint8_t saved = TMR3CN0 & TMR3CN0_TR3__BMASK;
    TMR3CN0 &= ~TMR3CN0_TR3__BMASK;
    TMR3CN0 |= TMR3CN0_TR3__BMASK;
    TMR3CN0 |= saved;
}

static inline void timers_configure(uint8_t clocks, uint8_t modes, uint8_t start) {
    CKCON0 = clocks;
    TMOD = modes;
    TCON |= start;
}
#endif
