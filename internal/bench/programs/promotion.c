unsigned int mix(unsigned int x, unsigned int y) {
    signed char delta = (int)(x & 255u) - 128;
    unsigned int z = y + delta + OFFSET;
    return z ^ (unsigned char)(delta + 17);
}
