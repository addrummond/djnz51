#ifndef __DJNZ51_TGMATH_H
#define __DJNZ51_TGMATH_H
#include <math.h>

// Use binary32 inside library routines. The controlling operand is
// unevaluated, so each argument is evaluated only by the selected call.
#ifdef __clang__
#define __tg(t,x) (x)
#define __tg_int(t,x) (x)
#else
// Deliberately leave double and long double without an association.
// A call to a single-precision routine must request narrowing explicitly.
#define __tg_type(t) _Generic((t), double: 0, long double: 0, __float24: (__float24)0.0f, default: 0.0f)
#define __tg(t,x) _Generic(__tg_type(t), __float24: (__float24)(x), float: (x))
#define __tg_int(t,x) _Generic(__tg_type(t), __float24: (x), float: (x))
#endif
#define acos(x) __tg((x), acosf(x))
#define asin(x) __tg((x), asinf(x))
#define atan(x) __tg((x), atanf(x))
#define cos(x) __tg((x), cosf(x))
#define sin(x) __tg((x), sinf(x))
#define tan(x) __tg((x), tanf(x))
#define acosh(x) __tg((x), acoshf(x))
#define asinh(x) __tg((x), asinhf(x))
#define atanh(x) __tg((x), atanhf(x))
#define cosh(x) __tg((x), coshf(x))
#define sinh(x) __tg((x), sinhf(x))
#define tanh(x) __tg((x), tanhf(x))
#define exp(x) __tg((x), expf(x))
#define exp2(x) __tg((x), exp2f(x))
#define expm1(x) __tg((x), expm1f(x))
#define log(x) __tg((x), logf(x))
#define log10(x) __tg((x), log10f(x))
#define log1p(x) __tg((x), log1pf(x))
#define log2(x) __tg((x), log2f(x))
#define logb(x) __tg((x), logbf(x))
#define cbrt(x) __tg((x), cbrtf(x))
#define fabs(x) __tg((x), fabsf(x))
#ifdef __clang__
#define sqrt(x) (sqrt)(x)
#else
#define sqrt(x) _Generic((x), __float24: (__float24)sqrtf(x), float: sqrtf(x), long double: (long double)(sqrt)(x), default: (sqrt)(x))
#endif
#define ceil(x) __tg((x), ceilf(x))
#define floor(x) __tg((x), floorf(x))
#define nearbyint(x) __tg((x), nearbyintf(x))
#define rint(x) __tg((x), rintf(x))
#define round(x) __tg((x), roundf(x))
#define trunc(x) __tg((x), truncf(x))
#define atan2(x,y) __tg((x)+(y), atan2f(x,y))
#define pow(x,y) __tg((x)+(y), powf(x,y))
#define hypot(x,y) __tg((x)+(y), hypotf(x,y))
#define fmod(x,y) __tg((x)+(y), fmodf(x,y))
#define remainder(x,y) __tg((x)+(y), remainderf(x,y))
#define copysign(x,y) __tg((x)+(y), copysignf(x,y))
#define fdim(x,y) __tg((x)+(y), fdimf(x,y))
#define fmax(x,y) __tg((x)+(y), fmaxf(x,y))
#define fmin(x,y) __tg((x)+(y), fminf(x,y))
#define ldexp(x,n) __tg((x), ldexpf(x,n))
#define frexp(x,n) __tg((x), frexpf(x,n))
#define scalbn(x,n) __tg((x), scalbnf(x,n))
#define scalbln(x,n) __tg((x), scalblnf(x,n))
#define ilogb(x) __tg_int(x,ilogbf(x))
#define lrint(x) __tg_int(x,lrintf(x))
#define llrint(x) __tg_int(x,llrintf(x))
#define lround(x) __tg_int(x,lroundf(x))
#define llround(x) __tg_int(x,llroundf(x))
#define remquo(x,y,q) __tg((x)+(y), remquof(x,y,q))
#define fma(x,y,z) __tg((x)+(y)+(z), fmaf(x,y,z))
#define erf(x) __tg((x), erff(x))
#define erfc(x) __tg((x), erfcf(x))
#define tgamma(x) __tg((x), tgammaf(x))
#define lgamma(x) __tg((x), lgammaf(x))
#ifndef __clang__
static inline __float24 __next24(__float24 x,__float24 y) {
    if (isunordered(x,y)) return NAN;
    if (x == y) return y;
    if (!x) return copysignf(__DJNZ51_FLT24_TRUE_MIN,y);
    unsigned long u = __fp_bits(x);
    if ((y > x) != signbit(x)) u += 256;
    else u -= 256;
    return __fp_value(u);
}
#define nextafter(x,y) _Generic(__tg_type((x)+(y)), __float24: __next24, float: nextafterf)(x,y)
#else
#define nextafter(x,y) nextafterf(x,y)
#endif
#endif
