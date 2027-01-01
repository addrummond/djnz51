#ifndef HEADER_HELPER_H
#define HEADER_HELPER_H

#include <stdint.h>

#ifdef INLINE_LINKAGE
#define HEADER_SCOPE [[djnz51::extended_inline]] inline
#define TABLE_SCOPE [[djnz51::extended_inline]] inline
#else
#define HEADER_SCOPE static inline
#define TABLE_SCOPE static
#endif

extern volatile uint8_t input, output;

#ifdef LOOKUP
TABLE_SCOPE const uint8_t levels[] = {
    0, 1, 3, 6, 10, 15, 21, 28, 36, 45, 55, 66, 78, 91, 105, 120
};
#endif

HEADER_SCOPE uint8_t helper(uint8_t x) {
#if defined(LOOKUP)
    return levels[x & 15];
#elif defined(POLL)
    while (input & 128) {}
    output = x;
    while (input & 128) {}
    return input;
#elif defined(LOOP)
    for (uint8_t i = 0; i < 8; ++i) {
        if (x & 128)
            x = (x << 1) ^ 7;
        else
            x <<= 1;
    }
    return x;
#else
    return (x & 7) | 0x40;
#endif
}

#endif
