#ifndef BOARD_GPIO_H
#define BOARD_GPIO_H

#include <board/detail/target.h>
#include <device.h>
#include <djnz51.h>

struct gpio_p0_plan {
    uint8_t push_pull;
    uint8_t open_drain;
    uint8_t skip;
    uint8_t route;
};

static inline void gpio_p0_mode(struct gpio_p0_plan *plan, uint16_t pin, bool push_pull) {
    djnz51_consteval_assert(pin < 8, "P0 pin must be in range 0 to 7");
    const uint8_t mask = 1u << pin;
    if (push_pull) {
        djnz51_consteval_assert((plan->open_drain & mask) == 0,
                                 "Conflicting P0 output modes");
        plan->push_pull |= mask;
    } else {
        djnz51_consteval_assert((plan->push_pull & mask) == 0,
                                 "Conflicting P0 output modes");
        plan->open_drain |= mask;
    }
}

static inline void gpio_p0_skip(struct gpio_p0_plan *plan, uint16_t pin, bool skip) {
    djnz51_consteval_assert(pin < 8, "P0 pin must be in range 0 to 7");
    const uint8_t mask = 1u << pin;
    if (skip) {
        djnz51_consteval_assert((plan->route & mask) == 0,
                                 "Conflicting P0 crossbar assignments");
        plan->skip |= mask;
    } else {
        djnz51_consteval_assert((plan->skip & mask) == 0,
                                 "Conflicting P0 crossbar assignments");
        plan->route |= mask;
    }
}

static inline void gpio_p0_output(struct gpio_p0_plan *plan, uint16_t pin) {
    gpio_p0_mode(plan, pin, true);
    gpio_p0_skip(plan, pin, true);
}

#define __djnz51_gpio_p0_validate(plan) \
    djnz51_consteval_assert((((plan).push_pull & (plan).open_drain) | \
                             ((plan).skip & (plan).route)) == 0, \
                              "Conflicting P0 configuration masks")

#define __djnz51_gpio_p0_write(plan) do { \
    if ((plan).open_drain) { \
        P0MDOUT = (P0MDOUT & ~(plan).open_drain) | (plan).push_pull; \
    } else if ((plan).push_pull) { \
        P0MDOUT |= (plan).push_pull; \
    } \
    if ((plan).route) { \
        P0SKIP = (P0SKIP & ~(plan).route) | (plan).skip; \
    } else if ((plan).skip) { \
        P0SKIP |= (plan).skip; \
    } \
} while (0)

/* Requires SFR page 0x00. Pass the local plan variable by name. */
#define gpio_p0_apply_page0(plan) do { \
    __djnz51_gpio_p0_validate(plan); \
    __djnz51_gpio_p0_write(plan); \
} while (0)

/* Changing SFRPAGE requires ISRs to preserve the page or be disabled. */
#define gpio_p0_apply(plan) do { \
    __djnz51_gpio_p0_validate(plan); \
    if ((plan).push_pull | (plan).open_drain | (plan).skip | (plan).route) { \
        const uint8_t __djnz51_gpio_saved_page = SFRPAGE; \
        SFRPAGE = P0MDOUT_PAGE; \
        __djnz51_gpio_p0_write(plan); \
        SFRPAGE = __djnz51_gpio_saved_page; \
    } \
} while (0)

#endif
