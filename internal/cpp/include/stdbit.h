#ifndef __DJNZ51_STDBIT_H
#define __DJNZ51_STDBIT_H
#define __STDC_VERSION_STDBIT_H__ 202311L
#define __STDC_ENDIAN_LITTLE__ 1234
#define __STDC_ENDIAN_BIG__ 4321
#define __STDC_ENDIAN_NATIVE__ __STDC_ENDIAN_LITTLE__

// Loop counters fit in a byte at every supported precision. Keep shifts
// in the argument type and complement before counting at that width.
#define __DJNZ51_BITS(T,S,W) \
inline unsigned stdc_bit_width_##S(T v) { \
    unsigned char n=0; while (v) { ++n; v>>=1; } return n; \
} \
inline unsigned stdc_leading_zeros_##S(T v) { return W-stdc_bit_width_##S(v); } \
inline unsigned stdc_leading_ones_##S(T v) { return stdc_leading_zeros_##S((T)~v); } \
inline unsigned stdc_trailing_zeros_##S(T v) { \
    unsigned char n=0; if (!v) return W; \
    while (!(v&1)) { ++n; v>>=1; } return n; \
} \
inline unsigned stdc_trailing_ones_##S(T v) { return stdc_trailing_zeros_##S((T)~v); } \
inline unsigned stdc_first_leading_one_##S(T v) { return v ? 1+stdc_leading_zeros_##S(v) : 0; } \
inline unsigned stdc_first_leading_zero_##S(T v) { return stdc_first_leading_one_##S((T)~v); } \
inline unsigned stdc_first_trailing_one_##S(T v) { return v ? 1+stdc_trailing_zeros_##S(v) : 0; } \
inline unsigned stdc_first_trailing_zero_##S(T v) { return stdc_first_trailing_one_##S((T)~v); } \
inline unsigned stdc_count_ones_##S(T v) { \
    unsigned char n=0; while (v) { v &= v-1; ++n; } return n; \
} \
inline unsigned stdc_count_zeros_##S(T v) { return W-stdc_count_ones_##S(v); } \
inline _Bool stdc_has_single_bit_##S(T v) { return v && !(v & (v-1)); } \
inline T stdc_bit_floor_##S(T v) { \
    if (!v) return 0; return (T)1 << (stdc_bit_width_##S(v)-1); \
} \
inline T stdc_bit_ceil_##S(T v) { \
    if (v<=1) return 1; return stdc_bit_floor_##S(v-1)<<1; \
}

__DJNZ51_BITS(unsigned char,uc,8)
__DJNZ51_BITS(unsigned short,us,16)
__DJNZ51_BITS(unsigned int,ui,16)
__DJNZ51_BITS(unsigned long,ul,32)
__DJNZ51_BITS(unsigned long long,ull,64)
#if defined(__DJNZ51__) && !defined(__clang__)
__DJNZ51_BITS(unsigned __int24,u24,24)
#define __DJNZ51_BITS24(f) unsigned __int24: f##_u24,
#else
#define __DJNZ51_BITS24(f)
#endif
#undef __DJNZ51_BITS

#define __DJNZ51_BIT(f,x) _Generic((x), unsigned char: f##_uc, unsigned short: f##_us, \
    unsigned int: f##_ui, __DJNZ51_BITS24(f) unsigned long: f##_ul, unsigned long long: f##_ull)(x)
#define stdc_leading_zeros(x) __DJNZ51_BIT(stdc_leading_zeros,x)
#define stdc_leading_ones(x) __DJNZ51_BIT(stdc_leading_ones,x)
#define stdc_trailing_zeros(x) __DJNZ51_BIT(stdc_trailing_zeros,x)
#define stdc_trailing_ones(x) __DJNZ51_BIT(stdc_trailing_ones,x)
#define stdc_first_leading_zero(x) __DJNZ51_BIT(stdc_first_leading_zero,x)
#define stdc_first_leading_one(x) __DJNZ51_BIT(stdc_first_leading_one,x)
#define stdc_first_trailing_zero(x) __DJNZ51_BIT(stdc_first_trailing_zero,x)
#define stdc_first_trailing_one(x) __DJNZ51_BIT(stdc_first_trailing_one,x)
#define stdc_count_zeros(x) __DJNZ51_BIT(stdc_count_zeros,x)
#define stdc_count_ones(x) __DJNZ51_BIT(stdc_count_ones,x)
#define stdc_has_single_bit(x) __DJNZ51_BIT(stdc_has_single_bit,x)
#define stdc_bit_width(x) __DJNZ51_BIT(stdc_bit_width,x)
#define stdc_bit_floor(x) __DJNZ51_BIT(stdc_bit_floor,x)
#define stdc_bit_ceil(x) __DJNZ51_BIT(stdc_bit_ceil,x)
#endif
