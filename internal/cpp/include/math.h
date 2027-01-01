#ifndef __DJNZ51_MATH_H
#define __DJNZ51_MATH_H
#include <float.h>
#include <limits.h>

typedef float float_t;
typedef double double_t;
#define HUGE_VAL ((double)INFINITY)
#define HUGE_VALL ((long double)INFINITY)
#define INFINITY (1.0f/0.0f)
#define HUGE_VALF INFINITY
#define NAN (0.0f/0.0f)
#define FP_ZERO 0
#define FP_SUBNORMAL 1
#define FP_NORMAL 2
#define FP_INFINITE 3
#define FP_NAN 4
#define FP_ILOGB0 INT_MIN
#define FP_ILOGBNAN INT_MAX
#define MATH_ERRNO 1
#define MATH_ERREXCEPT 2
#define math_errhandling 0

union __fp_word { float f; unsigned long u; };
inline unsigned long __fp_bits(float x) {
    union __fp_word w;
    w.f = x;
    return w.u;
}
inline float __fp_value(unsigned long x) {
    union __fp_word w;
    w.u = x;
    return w.f;
}
inline int __fp_class(float x) {
    const unsigned long u = __fp_bits(x) & 0x7fffffffUL;
    if (!u) return FP_ZERO;
    if (u < 0x800000UL) return FP_SUBNORMAL;
    if (u < 0x7f800000UL) return FP_NORMAL;
    if (u == 0x7f800000UL) return FP_INFINITE;
    return FP_NAN;
}
// The low 48 bits of the union hold the little-endian double.
union __fp_wide { double d; unsigned long long u; };
inline unsigned long long __fp_bits48(double x) {
    union __fp_wide w;
    w.u = 0;
    w.d = x;
    return w.u;
}
inline int __fp_class48(double x) {
    const unsigned long long u = __fp_bits48(x) & 0x7fffffffffffULL;
    if (!u) return FP_ZERO;
    if (u < 0x8000000000ULL) return FP_SUBNORMAL;
    if (u < 0x7f8000000000ULL) return FP_NORMAL;
    if (u == 0x7f8000000000ULL) return FP_INFINITE;
    return FP_NAN;
}
#define __fp_select(t,wide,narrow) _Generic((t), double: wide, long double: wide, default: narrow)
#define fpclassify(x) __fp_select(x,__fp_class48,__fp_class)(x)
#define signbit(x) __fp_select(x,(int)(__fp_bits48(x) >> 47),(int)(__fp_bits(x) >> 31))
#define isfinite(x) (fpclassify(x) <= FP_NORMAL)
#define isnormal(x) (fpclassify(x) == FP_NORMAL)
#define isnan(x) (fpclassify(x) == FP_NAN)
#define isinf(x) (fpclassify(x) == FP_INFINITE)
#define isgreater(x,y) ((x) > (y))
#define isgreaterequal(x,y) ((x) >= (y))
#define isless(x,y) ((x) < (y))
#define islessequal(x,y) ((x) <= (y))
inline int __fp_lg(float x, float y) { return x < y || x > y; }
inline int __fp_unordered(float x, float y) { return isnan(x) || isnan(y); }
inline int __fp_lg48(double x, double y) { return x < y || x > y; }
inline int __fp_unordered48(double x, double y) { return isnan(x) || isnan(y); }
#define islessgreater(x,y) __fp_select((x)+(y),__fp_lg48,__fp_lg)(x,y)
#define isunordered(x,y) __fp_select((x)+(y),__fp_unordered48,__fp_unordered)(x,y)

inline float fabsf(float x) { return __fp_value(__fp_bits(x) & 0x7fffffffUL); }
inline float copysignf(float x,float y) {
    return __fp_value((__fp_bits(x) & 0x7fffffffUL) | (__fp_bits(y) & 0x80000000UL));
}
inline float fmaxf(float x,float y) {
    if (isnan(y) || x > y || (x == y && signbit(y))) return x;
    return y;
}
inline float fminf(float x,float y) {
    if (isnan(y) || x < y || (x == y && signbit(x))) return x;
    return y;
}
inline float fdimf(float x,float y) { return x <= y ? 0 : x-y; }
inline float nextafterf(float x,float y) {
    if (isunordered(x,y)) return NAN;
    if (x == y) return y;
    if (!x) return copysignf(FLT_TRUE_MIN,y);
    unsigned long u = __fp_bits(x);
    if ((y > x) != signbit(x)) u++;
    else u--;
    return __fp_value(u);
}

inline float truncf(float x) {
    const unsigned long u = __fp_bits(x);
    const int e = (unsigned char)(u >> 23);
    if (e >= 150) return x;
    if (e < 127) return __fp_value(u & 0x80000000UL);
    return __fp_value(u & (0xffffffffUL << (150-e)));
}
inline float floorf(float x) {
    const float i = truncf(x);
    return i > x ? i-1 : i;
}
inline float ceilf(float x) {
    const float i = truncf(x);
    return i < x ? i+1 : i;
}
inline float roundf(float x) {
    float i = truncf(x);
    if (fabsf(x-i) >= 0.5f) i += copysignf(1,x);
    return i;
}
inline float nearbyintf(float x) {
    if (fabsf(x) >= 0x1p23f) return x;
    const float bias = copysignf(0x1p23f,x);
    return copysignf((x+bias)-bias,x);
}
inline float rintf(float x) { return nearbyintf(x); }
inline long lrintf(float x) { return rintf(x); }
inline long long llrintf(float x) { return rintf(x); }
inline long lroundf(float x) { return roundf(x); }
inline long long llroundf(float x) { return roundf(x); }
inline float modff(float x,float *ip) {
    const float i = truncf(x);
    *ip = i;
    if (isinf(x)) return copysignf(0,x);
    return copysignf(x-i,x);
}

inline int ilogbf(float x) {
    unsigned long u = __fp_bits(x) & 0x7fffffffUL;
    if (!u) return FP_ILOGB0;
    if (u >= 0x7f800000UL) return INT_MAX;
    int e = u >> 23;
    if (e) return e-127;
    e = -126;
    while (u < 0x800000UL) { u <<= 1; e--; }
    return e;
}
inline float logbf(float x) {
    if (!x) return -INFINITY;
    if (!isfinite(x)) return fabsf(x);
    return ilogbf(x);
}
inline float scalbnf(float x,int n) {
    if (!x || !isfinite(x)) return x;
    if (n > 276) return copysignf(INFINITY,x);
    if (n < -276) return copysignf(0,x);
    while (n > 127) { x *= 0x1p127f; n -= 127; }
    // Leave room to round subnormals just once in the final product.
    while (n < -126) { x *= 0x1p-100f; n += 100; }
    return x * __fp_value((unsigned long)(n+127) << 23);
}
inline float scalblnf(float x,long n) {
    if (n > 300) n = 300;
    if (n < -300) n = -300;
    return scalbnf(x,n);
}
inline float ldexpf(float x,int n) { return scalbnf(x,n); }
inline float frexpf(float x,int *exp) {
    int e = 0;
    if (x && isfinite(x)) e = ilogbf(x)+1;
    *exp = e;
    return scalbnf(x,-e);
}

inline float sqrtf(float x) {
    // Restoring square root. Bring down two bits at a time. The
    // final integer remainder tells which root is closer.
    const unsigned long u = __fp_bits(x);
    if (!(u & 0x7fffffffUL)) return x;
    if (u >> 31) return NAN;
    if (u >= 0x7f800000UL) return x;
    int e = u >> 23;
    unsigned long r = u & 0x7fffffUL;
    if (!e) {
        e++;
        while (r < 0x800000UL) { r <<= 1; e--; }
    } else r |= 0x800000UL;
    if (!(e & 1)) r <<= 1;
    // Accumulate twice the root to keep the next trial bit clear.
    unsigned long twice = 0;
    for (unsigned long bit = 0x800000UL; bit; bit >>= 1) {
        const unsigned long trial = twice | bit;
        if (r >= trial) { r -= trial; twice = trial + bit; }
        r <<= 1;
    }
    if (r > twice) twice += 2;
    return __fp_value((((unsigned long)((e + 125) >> 1) << 24) + twice) >> 1);
}
// Restoring square root for the 40-bit significand. Keep the two high
// bytes of the integer view clear even when the argument is subnormal.
inline double sqrt(double x) {
    union { double value; unsigned long long bits; } u;
    u.bits = 0;
    u.value = x;
    unsigned long long r = u.bits & 0x7fffffffffffULL;
    if (!r) return x;
    if (u.bits >> 47) return NAN;
    if (r >= 0x7f8000000000ULL) return x;
    int e = (int)(r >> 39) - 127;
    r &= 0x7fffffffffULL;
    if (e == -127) {
        ++e;
        while (r < 0x8000000000ULL) { r <<= 1; --e; }
    } else r |= 0x8000000000ULL;
    if (e & 1) r <<= 1;
    unsigned long long root = 0;
    for (unsigned long long bit = 0x8000000000ULL; bit; bit >>= 1) {
        const unsigned long long trial = (root << 1) + bit;
        if (r >= trial) { r -= trial; root += bit; }
        r <<= 1;
    }
    if (r > (root << 1)) ++root;
    u.bits = ((unsigned long long)((e >> 1) + 126) << 39) + root;
    return u.value;
}

inline float hypotf(float x,float y) {
    if (isinf(x) || isinf(y)) return INFINITY;
    x = fabsf(x);
    y = fabsf(y);
    if (x < y) { const float z = x; x = y; y = z; }
    if (!x) return y;
    y /= x;
    return x * sqrtf(1+y*y);
}

// Reduce to a short interval around 1 and sum the odd series for
// 2*atanh((m-1)/(m+1)). The exponent contributes an integer to log2.
[[djnz51::private]] inline float __log_series(float z) {
    const float w = z*z;
    float r = 1.0f/11;
    r = 1.0f/9+w*r;
    r = 1.0f/7+w*r;
    r = 1.0f/5+w*r;
    r = 1.0f/3+w*r;
    return (1+w*r)*(2*z);
}
inline float log2f(float x) {
    if (x < 0) return NAN;
    if (!x) return -INFINITY;
    if (!isfinite(x)) return x;
    int e = 0;
    if (x < FLT_MIN) { x *= 0x1p24f; e = -24; }
    const unsigned long bits = __fp_bits(x);
    e += (int)(bits >> 23)-127;
    float m = __fp_value((bits & 0x7fffffUL) | 0x3f800000UL);
    if (m > 1.41421356f) { m *= 0.5f; e++; }
    return e + 1.44269504f*__log_series((m-1)/(m+1));
}
inline float logf(float x) { return 0.69314718f*log2f(x); }
inline float log10f(float x) { return 0.301029996f*log2f(x); }
inline float log1pf(float x) {
    if (fabsf(x) < 0x1p-24f) return x;
    if (fabsf(x) < 0.25f) return __log_series(x/(2+x));
    return 0.69314718f*log2f(1+x);
}
[[djnz51::private]] inline float __exp_series(float r) {
    float y = 1;
    for (int k = 8; k > 1; k--) y = 1 + r*y/k;
    return r*y;
}
inline float exp2f(float x) {
    if (x >= 128) return INFINITY;
    if (x <= -150) return 0;
    if (isnan(x)) return x;
    const int n = roundf(x);
    return scalbnf(1+__exp_series((x-n)*0.69314718f),n);
}
inline float expf(float x) {
    if (x > 89) return INFINITY;
    if (x < -104) return 0;
    if (isnan(x)) return x;
    const int n = roundf(x*1.44269504f);
    const float r = (x-n*0.693115234375f)-n*0.0000319461836f;
    return scalbnf(1+__exp_series(r),n);
}
inline float expm1f(float x) {
    if (fabsf(x) < 0.35f) return __exp_series(x);
    return expf(x)-1;
}
inline float powf(float x,float y) {
    if (x == 1 || !y) return 1;
    if (isunordered(x,y)) return NAN;
    const float a = fabsf(x);
    if (isinf(y)) {
        if (a == 1) return 1;
        return (a > 1) == (y > 0) ? INFINITY : 0;
    }
    if (x < 0 && isfinite(x) && truncf(y) != y) return NAN;
    const float r = exp2f(y*log2f(a));
    if (signbit(x) && truncf(y) == y && fabsf(y) < 0x1p24f && ((long)y & 1)) return -r;
    return r;
}
inline float cbrtf(float x) {
    if (!x || !isfinite(x)) return x;
    const float a = fabsf(x);
    const float y = exp2f(log2f(a)/3);
    return copysignf((2*y+a/(y*y))/3,x);
}

// Binary long division keeps the remainder exact even when the quotient
// exceeds the integer range. Retain seven low bits for remquo.
[[djnz51::private]] inline float __rem(float x,float y,int nearest,int *quo) {
    *quo = 0;
    if (!y || !isfinite(x) || isnan(y)) return NAN;
    if (isinf(y) || !x) return x;
    float a = fabsf(x);
    const float b = fabsf(y);
    int n = ilogbf(a)-ilogbf(b);
    unsigned char q = 0;
    if (n >= 0) {
        float d = scalbnf(b,n);
        if (isinf(d)) { n--; d = scalbnf(b,n); }
        while (n >= 0) {
            q <<= 1;
            if (a >= d) { a -= d; q++; }
            d *= 0.5f;
            n--;
        }
    }
    if (nearest && (a > b-a || (a == b-a && (q & 1)))) { a -= b; q++; }
    q &= 127;
    *quo = signbit(x) == signbit(y) ? q : -q;
    return signbit(x) ? -a : a;
}
inline float fmodf(float x,float y) { int q; return __rem(x,y,0,&q); }
inline float remainderf(float x,float y) { int q; return __rem(x,y,1,&q); }
inline float remquof(float x,float y,int *q) { return __rem(x,y,1,q); }

// Little-endian digits of floor(2^192 * 2/pi).
inline const unsigned char __two_over_pi[24] = {
    0x41,0x90,0x43,0x3c,0x99,0x95,0x62,0xdb,
    0xc0,0xdd,0x34,0xf5,0xd1,0x57,0x27,0xfc,
    0x29,0x15,0x44,0x4e,0x6e,0x83,0xf9,0xa2
};

// Multiply the 24-bit significand one byte at a time. Keep only the
// quadrant and 54 fractional bits, even for the largest finite inputs.
[[djnz51::private]] inline float __reduce_angle(float x,int *quadrant) {
    *quadrant = 0;
    if (x <= 0.78539816f) return x;
    const unsigned long bits = __fp_bits(x);
    const unsigned long m = (bits & 0x7fffffUL) | 0x800000UL;
    const int shift = 192+23+127-54-(int)(bits >> 23);
    const int start = shift >> 3;
    unsigned long carry = 0;
    unsigned long long window = 0;
    for (int i = 0; i < start+8; i++) {
        if (i < 24) carry += m*__two_over_pi[i];
        if (i >= start) window = (window >> 8) | ((unsigned long long)carry << 56);
        carry >>= 8;
    }
    window >>= shift & 7;
    *quadrant = ((window + (1ULL << 53)) >> 54) & 3;
    const long long fraction = (long long)(window << 10) >> 10;
    return (float)fraction*0x1.921fb6p-54f;
}
[[djnz51::private]] inline float __trig(float x,int cosine) {
    if (!isfinite(x)) return NAN;
    int q;
    const float r = __reduce_angle(fabsf(x),&q);
    q += cosine;
    const float z = r*r;
    float v;
    if (q & 1) v = 1-z*(0.5f-z*(1.0f/24-z*(1.0f/720-z/40320)));
    else v = r*(1-z*(1.0f/6-z*(1.0f/120-z*(1.0f/5040-z/362880))));
    if (((q & 2) != 0) != (!cosine && signbit(x))) return -v;
    return v;
}
inline float sinf(float x) { return __trig(x,0); }
inline float cosf(float x) { return __trig(x,1); }
inline float tanf(float x) { return sinf(x)/cosf(x); }

inline float atanf(float x) {
    float a = fabsf(x);
    const int invert = a > 1;
    if (invert) a = 1/a;
    const int rotate = a > 0.41421356f;
    if (rotate) a = (a-1)/(a+1);
    const float z = a*a;
    float s = 0;
    for (int k = 19; k > 0; k -= 2) s = 1.0f/k - z*s;
    s *= a;
    if (rotate) s += 0.785398163f;
    if (invert) s = 1.570796327f-s;
    return copysignf(s,x);
}
inline float atan2f(float y,float x) {
    if (isunordered(x,y)) return NAN;
    float a;
    if (!y) a = 0;
    else if (!x) a = 1.570796327f;
    else if (isinf(x) && isinf(y)) a = 0.785398163f;
    else a = atanf(fabsf(y/x));
    if (signbit(x)) a = 3.141592654f-a;
    return copysignf(a,y);
}
inline float asinf(float x) { return atan2f(x,sqrtf((1-x)*(1+x))); }
inline float acosf(float x) { return atan2f(sqrtf((1-x)*(1+x)),x); }
inline float sinhf(float x) {
    const float a = fabsf(x);
    if (a > 20) return copysignf(expf(a-0.69314718f),x);
    const float u = expm1f(a);
    return copysignf(0.5f*(u+u/(1+u)),x);
}
inline float coshf(float x) {
    const float a = fabsf(x);
    if (a > 20) return expf(a-0.69314718f);
    const float y = expf(a);
    return 0.5f*(y+1/y);
}
inline float tanhf(float x) {
    if (fabsf(x) > 10) return copysignf(1,x);
    const float u = expm1f(2*fabsf(x));
    return copysignf(u/(u+2),x);
}
inline float asinhf(float x) {
    float a = fabsf(x);
    if (a < 0x1p-12f) return x;
    if (a > 0x1p12f) a = log2f(a)+1;
    else {
        const float t = sqrtf(1+a*a);
        a += a*a/(1+t);
        if (a < 0.25f) return copysignf(__log_series(a/(2+a)),x);
        a = log2f(1+a);
    }
    return copysignf(a*0.69314718f,x);
}
inline float acoshf(float x) {
    if (x < 1) return NAN;
    if (x > 0x1p12f) return (log2f(x)+1)*0.69314718f;
    float a = sqrtf((x-1)*(x+1));
    a += x-1;
    if (a < 0.25f) return __log_series(a/(2+a));
    return log2f(1+a)*0.69314718f;
}
inline float atanhf(float x) {
    const float a = fabsf(x);
    return copysignf(0.5f*log1pf(2*a/(1-a)),x);
}

inline float nanf(const char *tag) { return NAN; }

// Represent a finite magnitude as M * 2^(E-150), including subnormals.
[[djnz51::private]] inline unsigned long __sig(unsigned long u) {
    unsigned long m = u & 0x7fffffUL;
    if ((unsigned char)(u >> 23)) m |= 0x800000UL;
    return m;
}
[[djnz51::private]] inline int __exponent(unsigned long u) {
    const int e = (unsigned char)(u >> 23);
    return e ? e : 1;
}

// Preserve all 48 product bits. Only a distant operand can lose bits
// during alignment, in which case the low bit records inexactness.
inline float fmaf(float x,float y,float z) {
    const unsigned long a = __fp_bits(x);
    const unsigned long b = __fp_bits(y);
    unsigned long c = __fp_bits(z);
    if (!isfinite(x) || !isfinite(y) || !x || !y) return x*y+z;
    if (!isfinite(z)) return z;
    unsigned long sign = (a^b) & 0x80000000UL;
    unsigned long long m = (unsigned long long)__sig(a)*__sig(b);
    unsigned long long n = __sig(c);
    int e = __exponent(a)+__exponent(b)-300+60;
    int f = __exponent(c)-150+60;
    while (m < (1ULL<<60)) { m <<= 1; e--; }
    if (n) {
        while (n < (1ULL<<60)) { n <<= 1; f--; }
        if (e < f || (e == f && m < n)) {
            const unsigned long long tmp = n;
            n = m;
            m = tmp;
            const int t = e;
            e = f;
            f = t;
            sign = c & 0x80000000UL;
            c = a^b;
        }
        while (f < e && n > 1) { n = (n >> 1) | (n & 1); f++; }
        if ((sign^c) & 0x80000000UL) m -= n;
        else m += n;
        if (!m) return 0;
        while (m < (1ULL<<60)) { m <<= 1; e--; }
    }
    if (m >= (1ULL<<61)) { m = (m >> 1) | (m & 1); e++; }
    if (e > 127) return __fp_value(sign | 0x7f800000UL);
    if (e < -150) return __fp_value(sign);
    while (e < -126) { m = (m >> 1) | (m & 1); e++; }
    const unsigned long r = (m + ((1ULL<<36)-1) + ((m>>37)&1)) >> 37;
    return __fp_value(sign | (((unsigned long)(e+126)<<23) + r));
}

// For small arguments use the series for exp(x*x)*erf(x). In the
// positive tail evaluate the continued fraction for erfc directly.
[[djnz51::private]] inline float __erf_small(float a) {
    const float z = a*a;
    float s = 1;
    for (int i = 22; i > 0; i--) s = 1+2*z*s/(2*i+1);
    return 1.128379167f*a*expf(-z)*s;
}
[[djnz51::private]] inline float __error_function(float x,int complement) {
    const float a = fabsf(x);
    float r;
    if (a < 1.75f) {
        r = __erf_small(x);
        if (complement) return 1-r;
        return r;
    }
    else if (a > 11) r = 0;
    else {
        float t = 0;
        for (int i = 22; i > 0; i--) t = (0.5f*i)/(a+t);
        r = 0.564189584f*expf(-a*a)/(a+t);
    }
    if (complement) return x < 0 ? 2-r : r;
    return copysignf(1-r,x);
}
inline float erff(float x) { return __error_function(x,0); }
inline float erfcf(float x) { return __error_function(x,1); }

// Shift into the asymptotic region before applying Stirling's series.
// Reflection reduces negative arguments to a positive argument.
[[djnz51::private]] inline float __lg_positive(float a) {
    if (a == 1 || a == 2) return 0;
    float product = 1;
    while (a < 8) { product *= a; a++; }
    const float r = 1/a;
    const float z = r*r;
    const float correction = r*(1.0f/12-z*(1.0f/360-z/1260));
    product = log2f(product);
    const float v = log2f(a);
    return ((a-0.5f)*v-product)*0.69314718f-a+0.918938533f+correction;
}
inline float lgammaf(float x) {
    if (!isfinite(x)) return fabsf(x);
    if (x > 0) return __lg_positive(x);
    if (x == truncf(x)) return INFINITY;
    const float f = x-roundf(x);
    float r = 3.141592654f*f;
    const float z = r*r;
    float p = 1.0f/6227020800.0f;
    p = 1.0f/39916800-z*p;
    p = 1.0f/362880-z*p;
    p = 1.0f/5040-z*p;
    p = 1.0f/120-z*p;
    p = 1.0f/6-z*p;
    r = fabsf(r*(1-z*p));
    r = 1.144729886f-0.69314718f*log2f(r);
    return r-__lg_positive(1-x);
}
inline float tgammaf(float x) {
    if (!x) return copysignf(INFINITY,x);
    if (x < 0 && x == truncf(x)) return NAN;
    if (x > 0 && x <= 35 && x == truncf(x)) {
        float y = 1;
        for (int i = 2; i < x; i++) y *= i;
        return y;
    }
    const float result = expf(lgammaf(x));
    if (x < 0 && !((long)truncf(x) & 1)) return -result;
    return result;
}
#endif
