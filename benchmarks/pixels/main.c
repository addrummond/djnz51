#include "pixels.h"

volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;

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
