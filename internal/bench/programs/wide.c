#define ROTATE ((v << SHIFT) | (v >> (32 - SHIFT)))

unsigned int mix(unsigned int x, unsigned int y) {
    unsigned long v = ((unsigned long)x << 16) | y;
    unsigned long w = INITIAL;
    unsigned char j;
    for (j = 0; j < 5; ++j) {
        switch ((unsigned char)(v ^ x ^ j) & 3u) {
        case 0: v = CASE0; break;
        case 1: v = CASE1; continue;
        case 2: v = CASE2; break;
        default: v = DEFAULT_CASE; break;
        }
        w += v ^ j;
        if ((unsigned char)w == (unsigned char)x)
            break;
    }
    v ^= w;
    return (unsigned int)(v ^ (v >> 16));
}
