#define STORE(dst, lhs, op, rhs) dst = (unsigned int)lhs op rhs;
#define WHEN(value, mask) if (value & mask)

unsigned int mix(unsigned int x, unsigned int y) {
    unsigned char a = x, b = y, c = y >> 8, d = x ^ 165u;
    unsigned char *p = &a, *q = &b;
    if (x & 1u) p = &b;
    if (x & 2u) q = &a;
    STEPS
    return ((unsigned int)(a ^ c) << 8) | (b ^ d);
}
