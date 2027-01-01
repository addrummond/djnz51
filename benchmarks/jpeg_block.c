// Reduced from Sean Barrett et al., stb_image.h v2.34, JPEG block placement
// in stbi__jpeg_finish (public domain option, dual licensed MIT/Unlicense).
// https://github.com/nothings/stb/blob/master/stb_image.h
// Use 16-bit unsigned pixel offsets on the 8051. The caller supplies the
// padded stride and block coordinates. No pixel buffer or IDCT is needed.
#include <stdint.h>

volatile uint16_t stride, row, column, offset;

void main(void) {
    uint16_t y = row;
    uint16_t x = column;
    offset = stride * y * 8 + x * 8;
}
