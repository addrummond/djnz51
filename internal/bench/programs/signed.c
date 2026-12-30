#ifdef DIVISOR_SIGN
#define DENOMINATOR (DIVISOR_SIGN * ((int)(y & 16383u) + 2))
#endif

unsigned int mix(unsigned int x, unsigned int y) {
    WORD n = ((long)x - 32768L) * SCALE;
    WORD q = n / DENOMINATOR;
    WORD rem = n % DENOMINATOR;
    signed char b = (int)(y & 255u) - 128;
    unsigned int v = (unsigned int)q ^ (unsigned int)rem;
    if (q < b) v += OFFSET;
    if (rem > b) v ^= 0x8001u;
    return v ^ (unsigned int)((unsigned long)q >> 16);
}
