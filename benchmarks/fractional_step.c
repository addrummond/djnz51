// Generated probe. Split a signed fixed-point motion command into
// complete steps and the signed fraction to carry into the next update.
#include <stdint.h>

volatile int16_t motion, steps, residual;

void main(void) {
    int16_t delta = motion;
    steps = delta / 256;
    residual = delta % 256;
}
