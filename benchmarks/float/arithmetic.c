// Link all four binary32 operations and unsigned integer conversion.
// Volatile inputs keep the expression independent of constant folding.
#include <stdint.h>

volatile float x, y, z;
volatile uint32_t n;

void main(void) {
    z = (x - y) * x / y + n;
    __halt();
}
