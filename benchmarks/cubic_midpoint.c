// Reduced from Sean Barrett et al., stb_truetype.h v1.28, stbtt__tesselate_cubic
// (public domain option, dual licensed MIT/Unlicense).
// https://github.com/nothings/stb/blob/master/stb_truetype.h
// One coordinate of one subdivision. Replace float coordinates with
// signed bytes and round each intermediate midpoint toward zero.
volatile signed char a, b, c, d, midpoint;

void main(void) {
    int p = a, q = b, r = c, s = d;
    int left = (p + q) / 2;
    int middle = (q + r) / 2;
    int right = (r + s) / 2;
    int u = (left + middle) / 2;
    int v = (middle + right) / 2;
    midpoint = (u + v) / 2;
}
