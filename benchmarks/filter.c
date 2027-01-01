// First-order low-pass filter, one update per sample.
#include <stdint.h>

typedef __float24 real;
volatile uint16_t sample;
volatile real filtered;
void main(void) {
    for (;;) {
        real previous = filtered;
        filtered = previous + (real)0.1 * (sample - previous);
    }
}
