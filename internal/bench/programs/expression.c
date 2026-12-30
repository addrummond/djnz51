#ifdef USE_COMBINE
unsigned int combine(unsigned int u, unsigned int v) {
    return (u + v) ^ (u >> 3);
}
#endif

unsigned int mix(unsigned int x, unsigned int y) {
    y ^= FIRST;
    return SECOND + y;
}
