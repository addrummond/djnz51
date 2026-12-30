#include "format.h"
#include "pixels.h"

volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;

/* Preserve a frame of pixel data across display updates. */
#ifndef FRAME_BYTES
#define FRAME_BYTES 80
#endif
static unsigned char frame[FRAME_BYTES];

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request >= 64) {
            frame[request - 64] = sample;
            response = 0;
        } else if (request >= 40) {
            response = splat(shift_right(sample, request & PIXEL_SHIFT_MASK));
        } else if (request >= 32) {
            response = splat(shift_left(sample, request & PIXEL_SHIFT_MASK));
        } else if (request >= 24) {
            response = shift_right(sample, request & PIXEL_SHIFT_MASK);
        } else if (request >= 16) {
            response = shift_left(sample, request & PIXEL_SHIFT_MASK);
        } else if (request == 6) {
            response = frame[sample];
        } else if (request == 7) {
            response = splat(sample);
        } else {
            response = format_request(request, sample);
        }
    }
}
