/* Counter-based button debouncing. */
#include <stdint.h>

volatile uint8_t command;
volatile uint8_t sample;
volatile uint8_t response;
static uint8_t remaining;
static uint8_t request;

static uint8_t is_down(void) {
    if (sample)
        remaining = 10;
    else if (remaining)
        --remaining;
    return remaining != 0;
}

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request == 2) {
            remaining = 0;
            response = 0;
        } else {
            response = is_down();
        }
    }
}
