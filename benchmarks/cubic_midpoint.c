// Reduced from Sean Barrett et al., stb_truetype.h v1.28, stbtt__tesselate_cubic
// (public domain option, dual licensed MIT/Unlicense).
// https://github.com/nothings/stb/blob/master/stb_truetype.h
// One coordinate of one subdivision. Replace float coordinates with
// signed bytes and round each intermediate midpoint toward zero.
#include <stdint.h>

volatile int8_t a, b, c, d, midpoint;

void main(void) {
    int16_t p = a, q = b, r = c, s = d;
    int16_t left = (p + q) / 2;
    int16_t middle = (q + r) / 2;
    int16_t right = (r + s) / 2;
    int16_t u = (left + middle) / 2;
    int16_t v = (middle + right) / 2;
    midpoint = (u + v) / 2;
}
