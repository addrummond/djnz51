#ifndef DJNZ51_PIXELS_H
#define DJNZ51_PIXELS_H

#include <stdint.h>

#define PIXEL_SHIFT_MASK 7

uint8_t shift_left(uint8_t v, uint8_t n);
uint8_t shift_right(uint8_t v, uint8_t n);
uint8_t splat(uint8_t x);

#endif
