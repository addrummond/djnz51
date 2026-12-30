#include <board/config.h>

static const struct board_config run = {
    .package = PACKAGE_QFN20,
    .pins = {
        [1] = SMB0_SCL,
        [2] = SMB0_SDA,
        [10] = ANALOG_INPUT,
        [14] = GPIO_HIGH,
    },
    .smbus = { .mode = SMBUS_MASTER, .timebase = TIMER2_LOW },
};

static const struct board_config sleep = {
    .package = PACKAGE_QFN20, .mode = 1,
    .pins = { [10] = ANALOG_PARK, [14] = GPIO_LOW },
};

void main(void) {
    /* Reset page. Feed SMBus from Timer 2 low in split reload mode. */
    watchdog_disable();
    CKCON0 |= CKCON0_T2ML__SYSCLK;
    TMR2CN0 = TMR2CN0_T2SPLIT__8_BIT_RELOAD;
    TMR2RLL = 256 - 82;
    TMR2L = 256 - 82;
    TMR2CN0 |= TMR2CN0_TR2__RUN;
    board_apply(&run);

    /* Quiesce the idle bus before parking the pins. */
    SMB0CF &= ~SMB0CF_ENSMB__BMASK;
    TMR2CN0 &= ~TMR2CN0_TR2__BMASK;
    board_apply(&sleep);
}
