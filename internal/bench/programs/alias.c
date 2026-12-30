extern unsigned int history[4];

static unsigned int step(unsigned int x, unsigned int y) {
    if ((x ^ y) & MASK)
        return TRUE_EXPR;
    return FALSE_EXPR;
}

static unsigned int update(unsigned int *p, unsigned int *q, unsigned int v) {
    unsigned int saved = *q;
    *p = step(*p + v, saved);
    *q += *p ^ v;
    return (*p + saved) ^ *q;
}

unsigned int mix(unsigned int x, unsigned int y) {
    unsigned char i = x & 3u;
    unsigned char j = (x >> 2) & 3u;
    signed char delta = (int)(x & 255u) - 128;
    unsigned int z = y + delta * 3 + OFFSET;
    unsigned int first = update(history + i, history + j, z);
    unsigned int second;
    if (first < x || i == j)
        second = update(history + j, history + i, first ^ x);
    else
        second = step(z, first);
    return (first + second) ^ (z + history[j]) ^ (unsigned char)(delta + 17);
}
