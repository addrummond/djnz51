// Reduced from Sean Barrett et al., stb_image.h v2.34, stbi__create_png_image_raw
// (public domain option, dual licensed MIT/Unlicense).
// https://github.com/nothings/stb/blob/master/stb_image.h
// One channel, one bit per pixel. Express the original >> 3 as division
// by the number of bits per byte. Limit the width so rounding fits a word.
volatile unsigned width, row_bytes;

void main(void) {
    unsigned pixels = width;
    if (pixels <= 65528u)
        row_bytes = (pixels + 7u) / 8u;
}
