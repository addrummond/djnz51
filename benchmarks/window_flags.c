// Generated probe. Record both threshold alarms from a single sample.
#include <stdint.h>

volatile int16_t reading, low, high;
volatile uint8_t below, above;

void main(void) {
    int16_t sample = reading;
    below = sample < low;
    above = sample >= high;
}
