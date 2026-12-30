#ifndef __DJNZ51_STDLIB_H
#define __DJNZ51_STDLIB_H

#include <stddef.h>

#define RAND_MAX 32767
// One stream across translation units. Store the seed offset from one
// so the default stream needs only zero initialization.
#if defined(__DJNZ51__) && !defined(__clang__)
inline unsigned long __djnz_rand_state;
#else
extern unsigned long __djnz_rand_state;
#endif
inline void srand(unsigned seed) { __djnz_rand_state = seed - 1UL; }
inline int rand(void) {
    const unsigned long next = (__djnz_rand_state + 1UL) * 1103515245UL + 12345UL;
    __djnz_rand_state = next - 1UL;
    return (int)((next >> 16) & RAND_MAX);
}

inline int abs(int x) { return x < 0 ? -x : x; }
inline long labs(long x) { return x < 0 ? -x : x; }
inline long long llabs(long long x) { return x < 0 ? -x : x; }

typedef struct { int quot, rem; } div_t;
typedef struct { long quot, rem; } ldiv_t;
typedef struct { long long quot, rem; } lldiv_t;

inline div_t div(int a, int b) {
    const div_t result = {a / b, a % b};
    return result;
}
inline ldiv_t ldiv(long a, long b) {
    const ldiv_t result = {a / b, a % b};
    return result;
}
inline lldiv_t lldiv(long long a, long long b) {
    const lldiv_t result = {a / b, a % b};
    return result;
}

// Accumulate negative values directly so the most negative input fits.
#define __DJNZ51_DECIMAL(type, name) \
inline type name(const char *s) { \
    while (*s == ' ' || (*s >= '\t' && *s <= '\r')) ++s; \
    const int neg = *s == '-'; \
    if (neg || *s == '+') ++s; \
    type value = 0; \
    while (*s >= '0' && *s <= '9') { \
        value = value * 10 - (*s - '0'); \
        ++s; \
    } \
    return neg ? value : -value; \
}
__DJNZ51_DECIMAL(int, atoi)
__DJNZ51_DECIMAL(long, atol)
__DJNZ51_DECIMAL(long long, atoll)
#undef __DJNZ51_DECIMAL

#endif
