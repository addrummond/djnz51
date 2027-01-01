/* Pixel shifting and splatting. */
#include "pixels.h"

#ifdef __C51__
#define PIXEL_CODE code
#else
#define PIXEL_CODE
#endif

static const uint8_t PIXEL_CODE splat_table[16] = {
    0, 3, 12, 15, 48, 51, 60, 63,
    192, 195, 204, 207, 240, 243, 252, 255
};

uint8_t shift_left(uint8_t v, uint8_t n) {
    return v << n;
}

uint8_t shift_right(uint8_t v, uint8_t n) {
    return v >> n;
}

uint8_t splat(uint8_t x) {
    return splat_table[x & 15];
}
