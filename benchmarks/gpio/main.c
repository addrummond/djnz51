#include <device.h>
#ifndef GPIO_DIRECT
#include <board/gpio.h>
#endif

/* Code generation probe. Board initialization is outside this example. */
static inline void configure_outputs(void) {
#ifdef GPIO_DIRECT
#ifdef GPIO_PAGED
    uint8_t saved_page = SFRPAGE;
    SFRPAGE = P0MDOUT_PAGE;
#endif
    P0MDOUT |= 0x24;
    P0SKIP |= 0x24;
#ifdef GPIO_PAGED
    SFRPAGE = saved_page;
#endif
#endif
#ifndef GPIO_DIRECT
    struct gpio_p0_plan plan = {0};
    gpio_p0_output(&plan, 2);
    gpio_p0_output(&plan, 5);
#ifdef GPIO_PAGED
    gpio_p0_apply(plan);
#endif
#ifndef GPIO_PAGED
    gpio_p0_apply_page0(plan);
#endif
#endif
}

void main(void) {
    configure_outputs();
}
