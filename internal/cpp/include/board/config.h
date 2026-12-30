#ifndef BOARD_CONFIG_H
#define BOARD_CONFIG_H
#include <board/detail/target.h>
#include <djnz51.h>
#ifdef __DJNZ51__
#include <board/gpio.h>
#include <board/serial.h>
#include <board/system.h>
#endif
#include <board/smbus.h>

/* FREE leaves a digital input eligible for the crossbar. The default
   reserves an unused pin as a released, skipped digital input. */
enum board_role {
    PIN_UNUSED, GPIO_LOW, GPIO_HIGH, ANALOG_INPUT, SMB0_SDA, SMB0_SCL,
    UART0_TX, UART0_RX, CEX0_OUT, GPIO_FREE, OPEN_DRAIN_LOW,
    UART0_RX_GPIO_LOW, ANALOG_PARK, ANALOG_FREE, GPIO_INPUT
};
enum { UART_OFF, UART_FULL, UART_TX_ONLY };
/* The UART route alone consumes no timer. A fixed baud request and
   SMBus can share a fixed overflow only by explicit agreement. */
enum { TIMER1_EXCLUSIVE, TIMER1_UART_SMBUS };
struct board_config {
    uint8_t package, mode;
    uint8_t pins[21];
    struct smbus_config smbus;
    uint8_t uart, pca_outputs;
    uint8_t uart_timer1, timer1_retuned, timer1_share;
};
struct board_plan {
    uint8_t latch0, drive0, digital0, skip0;
    uint8_t latch1, drive1, digital1, skip1;
    uint8_t routes, pca, source, mode;
};

/* Fixed UART pins take priority. Remaining signals consume the
   unskipped pins in port order, starting with SDA then SCL. */
static inline void board_resolve(struct board_plan *p, const struct board_config *b) {
    djnz51_consteval_assert(b->package == PACKAGE_QFN20, "Unsupported package");
    djnz51_consteval_assert(!(b->pins[0] | b->pins[3] | b->pins[4] |
        b->pins[5] | b->pins[6] | b->pins[12]), "Reserved supply, reset or debug pad");
    djnz51_consteval_assert(b->smbus.mode <= SMBUS_MASTER &&
        b->smbus.timebase <= TIMER2_LOW && (b->smbus.mode || !b->smbus.timebase),
        "Invalid SMBus clock or mode");
    djnz51_consteval_assert(b->uart <= UART_TX_ONLY && b->pca_outputs <= 1,
        "Unsupported UART or PCA routing");
    const uint8_t smb_timer1 = b->smbus.mode && b->smbus.timebase == TIMER1_OVERFLOW;
    djnz51_consteval_assert(!b->uart_timer1 || b->uart, "UART timer needs a UART route");
    djnz51_consteval_assert(b->timer1_share ==
        ((smb_timer1 && b->uart_timer1) ? TIMER1_UART_SMBUS : TIMER1_EXCLUSIVE),
        "Declare Timer 1 sharing for UART and SMBus");
    djnz51_consteval_assert(!b->timer1_retuned || !(smb_timer1 || b->uart_timer1),
        "Runtime retuning conflicts with fixed Timer 1 clients");
    uint8_t bus = b->smbus.mode ? 2 : 0;
    uint8_t pca = b->pca_outputs;
    p->routes = (b->uart ? BOARD_UART_ROUTE : 0) |
                (bus ? BOARD_SMB_ROUTE : 0);
    p->source = b->smbus.timebase;
    p->mode = b->mode;
    p->pca = pca;
    for (uint8_t bit = 0; bit < 16; ++bit) {
        if (bit == 12) continue;
        const uint8_t pad = board_pad(bit);
        const uint8_t r = b->pins[pad];
        djnz51_consteval_assert(r <= GPIO_INPUT, "Unsupported pin role");
        djnz51_consteval_assert(r != ANALOG_INPUT || bit < 12, "Pad has no ADC input");
        const uint8_t skip = r == GPIO_INPUT || r == PIN_UNUSED || r == GPIO_LOW || r == GPIO_HIGH ||
            r == ANALOG_INPUT || r == ANALOG_PARK || r == UART0_RX_GPIO_LOW;
        if (b->uart && bit == 4) {
            djnz51_consteval_assert(r == UART0_TX, "UART TX requires P0.4");
        } else if (b->uart && bit == 5) {
            djnz51_consteval_assert(r == (b->uart == UART_FULL ? UART0_RX : UART0_RX_GPIO_LOW),
                "UART RX requires P0.5 or explicit TX-only GPIO sharing");
        } else if (!skip && bus) {
            djnz51_consteval_assert(r == (bus == 2 ? SMB0_SDA : SMB0_SCL),
                "SMBus requires SDA then SCL in crossbar order");
            --bus;
        } else if (!skip && pca) {
            djnz51_consteval_assert(r == CEX0_OUT, "PCA requires CEX0 on next available pin");
            --pca;
        } else {
            djnz51_consteval_assert(r < SMB0_SDA || r > UART0_RX_GPIO_LOW ||
                r == GPIO_FREE || r == OPEN_DRAIN_LOW, "Pin has no matching peripheral");
        }
        const uint8_t mask = 1u << (bit & 7);
        const uint8_t drive = r == GPIO_LOW || r == GPIO_HIGH || r == UART0_TX ||
            r == UART0_RX_GPIO_LOW || r == CEX0_OUT;
        const uint8_t digital = r != ANALOG_INPUT && r != ANALOG_PARK && r != ANALOG_FREE;
        const uint8_t high = r != GPIO_LOW && r != UART0_RX_GPIO_LOW && r != OPEN_DRAIN_LOW;
#ifndef BOARD_NO_METADATA
        djnz51_metadata("sb1.pin.v1", b->mode, pad, "role", b->pins[pad]);
        djnz51_metadata("sb1.pin.v1", b->mode, pad, "drive", drive);
        djnz51_metadata("sb1.pin.v1", b->mode, pad, "digital", digital);
        djnz51_metadata("sb1.pin.v1", b->mode, pad, "skip", skip);
        djnz51_metadata("sb1.pin.v1", b->mode, pad, "high", high);
#endif
        if (bit < 8) {
            if (drive) p->drive0 |= mask;
            if (digital) p->digital0 |= mask;
            if (high) p->latch0 |= mask;
            if (skip) p->skip0 |= mask;
        } else {
            if (drive) p->drive1 |= mask;
            if (digital) p->digital1 |= mask;
            if (high) p->latch1 |= mask;
            if (skip) p->skip1 |= mask;
        }
    }
    djnz51_consteval_assert(!bus && !pca, "Missing SMBus or PCA pins");
}

#ifdef __DJNZ51__
/* Distinguish writes on entry from the requested configuration. */
#ifdef BOARD_NO_METADATA
#define BOARD_TRANSITION(p, retained) ((void)0)
#else
#define BOARD_TRANSITION(p, retained) \
    djnz51_metadata("sb1.transition.v1", (p).mode, (retained), "retain", (retained))
#endif

/* Page zero. A retained transition leaves P0 latch, skips and XBR1/2
   untouched. P1.4 must always be excluded from the crossbar. */
#define board_ports_page0(p, retained) do { \
    BOARD_TRANSITION(p, retained); \
    if (!(retained)) P0 = (p).latch0; \
    P0MDOUT = (p).drive0; P0MDIN = (p).digital0; \
    if (!(retained)) P0SKIP = (p).skip0; \
    P1 = (p).latch1; P1MDOUT = (p).drive1; P1MDIN = (p).digital1; \
    if (!(retained)) P1SKIP = (p).skip1; \
    P1SKIP |= P1SKIP_B4__SKIPPED; \
    if (!(retained)) XBR2 = XBR2_XBARE__ENABLED; \
    XBR0 = (p).routes; \
    if (!(retained) && (p).pca) XBR1 = (p).pca; \
} while (0)

/* Complete port ownership, starting with reset crossbar state and
   the selected SMBus timebase running. Serialize page changes with ISRs. */
#define board_apply(config) do { \
    struct board_plan board_result = {0}; \
    board_resolve(&board_result, (config)); \
    const uint8_t board_page = SFRPAGE; SFRPAGE = 0; \
    board_ports_page0(board_result, 0); \
    if (board_result.routes & XBR0_SMB0E__BMASK) smbus_start(board_result.source); \
    SFRPAGE = board_page; \
} while (0)
#endif
#endif
