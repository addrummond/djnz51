#ifndef BOARD_SYSTEM_H
#define BOARD_SYSTEM_H
#include <board/detail/target.h>
#include <device.h>

/* Page zero. Disable the unlocked watchdog before clock or PCA setup. */
static inline void watchdog_disable(void) {
    PCA0MD &= ~PCA0MD_WDTE__BMASK;
}

static inline void hfosc_start(void) {
    HFO0CN |= HFO0CN_IOSCEN__ENABLED;
    while (!(HFO0CN & HFO0CN_IFRDY__BMASK)) {}
}

static inline void clock_select(uint8_t selection) {
    CLKSEL = selection;
    while (!(CLKSEL & CLKSEL_CLKRDY__BMASK)) {}
}

/* Caller unlocks the RTC and owns the indirect address until completion. */
static inline void rtc_config_write(uint8_t index, uint8_t data) {
    RTC0ADR = index;
    RTC0DAT = data;
    while (RTC0ADR & RTC0ADR_BUSY__BMASK) {}
}

#define pca_channel(channel, mode, high) do { \
    PCA0PWM &= ~PCA0PWM_ARSEL__BMASK; \
    PCA0CPM##channel = (mode); \
    PCA0CPH##channel = (high); \
} while (0)

static inline void adc_configure(uint8_t track, uint8_t config) {
    ADC0TK = track;
    ADC0CF = config;
}

static inline void interrupts_configure(uint8_t extended, uint8_t enables) {
    EIE1 = extended;
    IE = enables;
}
#endif
