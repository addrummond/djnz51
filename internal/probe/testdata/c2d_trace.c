#include <device.h>

// Emit a sequence byte and a foreground sample, each followed by its complement.
volatile uint8_t work;
static uint8_t seq, sample, index_bit, bits, remaining, low;

[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    if (remaining) {
        --remaining;
        return;
    }
    if (low) {
        P2_7 = 1;
        low = 0;
        if (index_bit == 32) {
            index_bit = 0;
            remaining = 12;
        }
        return;
    }
    P2_7 = 0;
    low = 1;
    if (index_bit == 0) {
        sample = work;
        bits = ++seq;
    }
    if (index_bit == 8) bits = (uint8_t)~seq;
    if (index_bit == 16) bits = sample;
    if (index_bit == 24) bits = (uint8_t)~sample;
    if (bits & 1) remaining = 2;
    bits >>= 1;
    ++index_bit;
}

void main(void) {
    PCA0MD &= (uint8_t)~PCA0MD_WDTE__BMASK;
    P2_7 = 1;
    P2MDOUT = 0;
    XBR2 = 0x40;
    CKCON0 = 0x10;
    TMR2H = TMR2RLH = 0xfe;
    TMR2L = TMR2RLL = 0;
    TMR2CN0_TR2 = 1;
    IE = 0xa0;
    for (;;) ++work;
}
