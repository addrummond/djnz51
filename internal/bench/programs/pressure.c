static unsigned int leaf(unsigned int x, unsigned int y) {
    return (LEAF) ^ (x + KEY);
}

static unsigned int left(unsigned int x, unsigned int y) {
    unsigned int saved = LEFT;
    unsigned int t = leaf(y, saved);
    return (t + leaf(x, t)) ^ (saved + y);
}

static unsigned int right(unsigned int x, unsigned int y) {
    unsigned int saved = RIGHT;
    unsigned int t = leaf(saved, x);
    return (t ^ leaf(t, y)) + (saved ^ x);
}

unsigned int mix(unsigned int x, unsigned int y) {
    unsigned int u = x + KEY;
    unsigned int v = y ^ INVERSE;
    unsigned int first, second;
    unsigned char i;
    for (i = 0; i < 3; ++i) {
        first = left(u, v);
        if ((first ^ y) & MASK)
            second = right(v, first);
        else
            second = left(first, u);
        v += first ^ x ^ i;
        u ^= second + y;
    }
    return (u + v) ^ (first - second);
}
