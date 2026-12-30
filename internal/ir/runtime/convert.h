// One instantiation for each conversion used in the linked program.
// FROM and TO are the integer storage types, including for real values.
#define FP_SYMBOL(bits, name) __fp##bits##_##name
#define FP(bits, name) FP_SYMBOL(bits, name)
#define SIGN(bits) (1ULL << ((bits) - 1))

TO CAST_NAME(FROM a) {
#if FROM_REAL && TO_REAL
#if TO_BITS > FROM_BITS
    return (TO)a << (TO_BITS - FROM_BITS);
#else
    // Round once to nearest even. Preserve NaN when its only payload
    // bits are among the discarded low bits.
#define SHIFT (FROM_BITS - TO_BITS)
#define HALF (1UL << (SHIFT - 1))
    if ((a & (FROM)(SIGN(FROM_BITS) - 1)) > (FROM)(255ULL << (FROM_BITS - 9)))
        return 511UL << (TO_BITS - 10);
    // The least significant retained bit breaks a halfway tie.
    return (a + (HALF - 1) + ((a >> SHIFT) & 1)) >> SHIFT;
#endif
#elif TO_REAL
    UWORD m = a;
#if FROM_SIGNED
    const unsigned char sign_byte = m >> (FROM_BITS - 8);
    if (sign_byte & 128) m = 0 - m;
#else
    const unsigned char sign_byte = 0;
#endif
    // The leading one sits below the overflow bit. The packer takes
    // the biased exponent minus one for the implicit bit.
    int e = 126 + TO_BITS - 2;
#if FROM_BITS >= TO_BITS
    while (m >= (UWORD)SIGN(TO_BITS)) {
        m = (m >> 1) | (m & 1);
        ++e;
    }
#endif
    return FP(TO_BITS, pack)(sign_byte, e, m, true);
#else
    // Drop fractional bits before applying the sign to truncate toward zero.
    int e = (unsigned char)(a >> (FROM_BITS - 9));
    if (e < 127) return 0;
    UWORD m = FP(FROM_BITS, mant)(a);
    e -= 127 + FROM_BITS - 9;
    while (e < 0) { m >>= 1; ++e; }
#if TO_BITS >= FROM_BITS
    while (e > 0) { m <<= 1; --e; }
#endif
#if TO_SIGNED
    if (a & (FROM)SIGN(FROM_BITS)) return 0 - m;
#endif
    return m;
#endif
}
