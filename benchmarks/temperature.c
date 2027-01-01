// 10-bit ADC, 3.3 V reference, 500 mV offset and 10 mV per degree C.
#include <stdint.h>

typedef __float24 real;
volatile uint16_t adc;
volatile real celsius;
void main(void) {
    celsius = adc * (real)(330.0f / 1024.0f) - (real)50;
}
