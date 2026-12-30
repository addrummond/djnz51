// Instantiated separately for each precision used by the linked program.
#if FP_BITS == 24
#define WORD unsigned __int24
#define FP(name) __fp24_##name
#elif FP_BITS == 32
#define WORD unsigned long
#define FP(name) __fp32_##name
#elif FP_BITS == 48
#define WORD __fp_word48
#define FP(name) __fp48_##name
#else
#error unsupported floating-point precision
#endif
#define FRAC (FP_BITS - 9)
#define PREC (FP_BITS - 8)

// One unsigned word holds a sign, eight exponent bits and FRAC fraction
// bits. Extended significands carry seven rounding bits, including sticky.
WORD FP(mant)(WORD a) {
    const WORD one = (WORD)1 << FRAC;
    WORD m = a & (one - 1);
    if ((unsigned char)(a >> FRAC)) m |= one;
    return m;
}

// Only bit 7 of sign_byte matters. Callers can pass the high byte
// directly without shifting the sign down and back up.
// e is the biased exponent minus one. Adding the hidden bit restores
// that one for normal numbers. Only sums and integer conversions can
// need left shifts, so product-only builds can omit that loop.
WORD FP(pack)(unsigned char sign_byte, int e, WORD m, bool normalize) {
    const WORD one = (WORD)128 << FRAC;
    // Beyond PREC+1 shifts even the largest m rounds to zero.
    if (e < -PREC-1) { m = 0; e = 0; }
    while (m >= (one << 1) || e < 0) {
        m = (m >> 1) | (m & 1);
        ++e;
    }
    if (e >= 254) { e = 255; m = 0; }
    unsigned char exp = e;
    if (normalize && exp != 255) {
        if (!m) exp = 0;
        while (m < one && exp) {
            m <<= 1;
            --exp;
        }
    }
    // The low byte includes the retained bit. Only an exact halfway
    // case with an even result must skip the rounding increment.
    // Adding the biased exponent lets a carry round into the next binade.
    if ((unsigned char)m != 64) m += 64;
    m >>= 7;
    m += (WORD)exp << FRAC;
    if (sign_byte & 128) m |= (WORD)1 << (FRAC+8);
    return m;
}

WORD FP(add)(WORD a, WORD b) {
    const WORD sign = (WORD)1 << (FRAC+8);
    const WORD inf = (WORD)255 << FRAC;
    if ((a & (sign-1)) < (b & (sign-1))) {
        const WORD z = a; a = b; b = z;
    }
    unsigned char e = a >> FRAC;
    unsigned char f = b >> FRAC;
    const unsigned char sign_diff = (a ^ b) >> (FP_BITS-8);
    if (e == 255) {
        if (f == 255 && (sign_diff & 128)) return inf | ((WORD)1 << (FRAC-1));
        return a;
    }
    const unsigned char sign_byte = a >> (FP_BITS-8);
    // Even at a power of two, the smaller operand cannot change
    // the rounded result beyond this gap.
    if ((unsigned char)(e-f) > PREC+1) return a;
    const WORD one = (WORD)1 << (FRAC+7);
    WORD x = (a << 7) & (one-1);
    WORD y = (b << 7) & (one-1);
    if (e) x |= one;
    else e = 1;
    if (f) y |= one;
    else f = 1;
    while (f < e) {
        y = (y >> 1) | (y & 1);
        ++f;
    }
    if (sign_diff & 128) {
        x -= y;
        if (!x) return 0;
    } else x += y;
    return FP(pack)(sign_byte, e-1, x, true);
}

WORD FP(product)(WORD a, WORD b, bool divide) {
    const WORD inf = (WORD)255 << FRAC;
    const unsigned char sign_byte = (a ^ b) >> (FP_BITS-8);
    const WORD one = (WORD)1 << FRAC;
    WORD y;
    // Process the right operand first. Multiplication needs the sum
    // of the exponents minus the bias (127) and the hidden bit (1).
    int e = -128;
    // Bit 0 records zero and bit 1 infinity. Both together mean NaN.
    unsigned char special = 0;
    // With a known normal right operand, zero, infinity and NaN on
    // the left need only a sign adjustment. Decode the left once.
    bool second = false;
    if (NORMAL_RHS) {
        const WORD sign = (WORD)1 << (FRAC+8);
        const WORD mag = a & (sign-1);
        if (!mag || mag >= inf) return a ^ (b & sign);
        e += (unsigned char)(b >> FRAC);
        if (divide) e = -3-e;
        y = (b & (one-1)) | one;
        b = a;
    }
    for (;;) {
        const unsigned char f = b >> FRAC;
        b &= one-1;
        e += f;
        if (!NORMAL_RHS && f == 255) {
            if (b) return inf | (one >> 1);
            special |= 2;
        } else if (f) b |= one;
        else if (!NORMAL_RHS && !b) special |= 1;
        else {
            b <<= 1;
            while (!(b & one)) { b <<= 1; --e; }
        }
        if (NORMAL_RHS || second) break;
        if (divide) {
            // The quotient has an extra bit, so its exponent before
            // adding the numerator is 127 - 2 - f, or -3 - (f - 128).
            e = -3-e;
            // Reciprocation exchanges zero and infinity.
            if (special) special ^= 3;
        }
        y = b;
        b = a;
        second = true;
    }
    WORD m = 0;
    WORD x = b;
    if (!NORMAL_RHS && special) {
        if (special == 3) return inf | (one >> 1);
        // With a zero significand, exponent 0 gives zero and 255 infinity.
        e = (unsigned char)(1-special);
    } else if (divide) {
        // x/y is in [1/2, 2). Use the whole word so that even a
        // quotient below one has its leading bit at the pack position.
        unsigned char n = PREC+8;
        while (n) {
            m <<= 1;
            if (x >= y) { x -= y; m |= 1; }
            x <<= 1;
            n--;
        }
        if (x) m |= 1;
    } else {
#if FP_BITS == 24
        // Two 16-bit significands fit exactly in a 32-bit product.
        // Keep the upper 24 bits and jam the discarded byte into bit 0.
        const unsigned long product = (unsigned long)(unsigned int)x * (unsigned int)y;
        m = (WORD)(product >> 8);
        if ((unsigned char)product) m |= 1;
#else
        x <<= 7;
        unsigned char n = PREC;
        do {
            m = (m >> 1) | (m & 1);
            if (y & 1) m += x;
            y >>= 1;
        } while (--n);
#endif
    }
    return FP(pack)(sign_byte, e, m, false);
}

// Return 2 for unordered. Negative magnitudes sort in reverse.
int FP(cmp)(WORD a, WORD b) {
    const WORD sign = (WORD)1 << (FRAC+8);
    const WORD inf = (WORD)255 << FRAC;
    if ((a & (sign-1)) > inf || (b & (sign-1)) > inf) return 2;
    if (a == b || !((a|b) & (sign-1))) return 0;
    if ((a ^ b) & sign) return (a & sign) ? -1 : 1;
    if (a & sign) return a > b ? -1 : 1;
    return a < b ? -1 : 1;
}
int FP(eq)(WORD a, WORD b) { return FP(cmp)(a,b) == 0; }
int FP(ne)(WORD a, WORD b) { return FP(cmp)(a,b) != 0; }
int FP(lt)(WORD a, WORD b) { return FP(cmp)(a,b) < 0; }
int FP(le)(WORD a, WORD b) { return FP(cmp)(a,b) <= 0; }
int FP(gt)(WORD a, WORD b) { return FP(cmp)(b,a) < 0; }
int FP(ge)(WORD a, WORD b) { return FP(cmp)(b,a) <= 0; }
