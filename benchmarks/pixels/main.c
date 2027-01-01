#include "pixels.h"

volatile uint8_t command;
volatile uint8_t sample;
volatile uint8_t response;
static uint8_t request;

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request >= 40) {
            response = splat(shift_right(sample, request & PIXEL_SHIFT_MASK));
        } else if (request >= 32) {
            response = splat(shift_left(sample, request & PIXEL_SHIFT_MASK));
        } else if (request >= 24) {
            response = shift_right(sample, request & PIXEL_SHIFT_MASK);
        } else if (request >= 16) {
            response = shift_left(sample, request & PIXEL_SHIFT_MASK);
        } else {
            response = splat(sample);
        }
    }
}
