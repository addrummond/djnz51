// On LB12F64E, -recursion-stack=512 fits sum(256) exactly.
// Each suspended caller needs the two bytes of n after the call.
#include <stdint.h>

volatile uint16_t input = 256;
volatile uint16_t result;

uint16_t sum(uint16_t n) {
    if (n == 0) return 0;
    return sum(n - 1) + n;
}

void main(void) {
    result = sum(input);
    __halt();
}
