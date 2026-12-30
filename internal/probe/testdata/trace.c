// Disposable EFM8SB1 C2 experiment. No pin or crossbar setup.
#include <device.h>

// Keep all fields above the monitor's direct register window.
struct State {
    uint8_t padding[35];
    uint8_t phase, ticks_lo, ticks_hi, max_delay, late;
    uint8_t left, counter, right, fault, sequence, boot, next, published;
};
[[djnz51::data]] volatile struct State state;
#ifdef RECORDER
[[djnz51::idata]] volatile uint8_t upper[27];
#else
[[djnz51::idata]] volatile uint8_t upper[3];
#endif
[[djnz51::xdata]] volatile uint8_t external[3];

#ifdef TIMER
[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    uint8_t delay = TMR2L;
    if (TMR2H != 0xf0) state.late = 1;
    if (delay > state.max_delay) state.max_delay = delay;
    if (++state.ticks_lo == 0) ++state.ticks_hi;
}
#endif

#ifdef RECORDER
// Eight slots at upper[3..26]. Zero invalidates a slot during reuse.
// Sequence 1..255 and slot index wrap independently.
void record(void) {
    uint8_t pos = 3 + 3 * state.next;
    upper[pos] = 0;
    upper[pos + 1] = state.counter;
    upper[pos + 2] = upper[1];
    if (++state.sequence == 0) state.sequence = 1;
    upper[pos] = state.sequence;
    state.next = (state.next + 1) & 7;
    if (state.published != 255) ++state.published;
}
#endif

void main(void) {
#ifdef RECORDER
#define ITERATIONS 5000
#else
#define ITERATIONS 50000
#endif
    PCA0MD &= (uint8_t)~PCA0MD_WDTE__BMASK;
    state.left = 0x59;
    state.counter = 0;
    state.right = 0xa6;
    upper[0] = 0x37;
    upper[1] = 0x55;
    upper[2] = 0xc8;
    external[0] = 0x1b;
    external[1] = 0xaa;
    external[2] = 0xe4;
    state.fault = 0;
    state.sequence = 0;
    state.boot = 0xbd;
    for (;;) {
#ifdef RECORDER
#ifdef TIMER
        CKCON0 = 0x10;
        TMR2H = TMR2RLH = 0xf0;
        TMR2L = TMR2RLL = 0;
        TMR2CN0_TR2 = 1;
        IE = 0xa0;
#endif
        state.phase = 0x61;
        for (uint8_t group = 0; group < 10; ++group) {
#else
        {
#endif
            for (unsigned i = 0; i < ITERATIONS; ++i) {
                ++state.counter;
                ++upper[1];
                ++external[1];
                if (state.left != 0x59 || state.right != 0xa6 ||
                    upper[0] != 0x37 || upper[2] != 0xc8 ||
                    external[0] != 0x1b || external[2] != 0xe4 ||
                    upper[1] != (uint8_t)(state.counter + 0x55) ||
                    external[1] != (uint8_t)(state.counter + 0xaa) ||
                    state.boot != 0xbd)
                    state.fault = 1;
            }
#ifdef RECORDER
            record();
#else
            ++state.sequence;
#endif
        }
#ifdef RECORDER
        state.phase = 0x62;
#ifdef TIMER
        IE = 0;
        TMR2CN0 = 0;
        state.ticks_lo = state.ticks_hi = state.max_delay = state.late = 0;
#endif
#endif
    }
}
