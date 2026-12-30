/* Pixel shifting and splatting. */
#include "pixels.h"

#ifdef __C51__
#define PIXEL_CODE code
#else
#define PIXEL_CODE
#endif

static const unsigned char PIXEL_CODE splat_table[16] = {
    0, 3, 12, 15, 48, 51, 60, 63,
    192, 195, 204, 207, 240, 243, 252, 255
};

unsigned char shift_left(unsigned char v, unsigned char n) {
    return v << n;
}

unsigned char shift_right(unsigned char v, unsigned char n) {
    return v >> n;
}

unsigned char splat(unsigned char x) {
    return splat_table[x & 15];
}
