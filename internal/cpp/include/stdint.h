#ifndef __DJNZ51_STDINT_H
#define __DJNZ51_STDINT_H

typedef signed char int8_t;
typedef unsigned char uint8_t;
typedef int int16_t;
typedef unsigned int uint16_t;
typedef long int32_t;
typedef unsigned long uint32_t;

#define INT8_MIN (-127 - 1)
#define INT8_MAX 127
#define UINT8_MAX 255
#define INT16_MIN (-32767 - 1)
#define INT16_MAX 32767
#define UINT16_MAX 65535U
#define INT32_MIN (-2147483647L - 1L)
#define INT32_MAX 2147483647L
#define UINT32_MAX 4294967295UL
#define PTRDIFF_MIN INT24_MIN
#define PTRDIFF_MAX INT24_MAX
#define SIZE_MAX 65535U

#define INT8_WIDTH 8
#define UINT8_WIDTH 8
#define INT16_WIDTH 16
#define UINT16_WIDTH 16
#define INT32_WIDTH 32
#define UINT32_WIDTH 32
#define PTRDIFF_WIDTH 24
#define SIZE_WIDTH 16

#ifdef __DJNZ51__
#ifdef __DJNZ51_FAR_POINTERS__
typedef __int24 intptr_t;
typedef unsigned __int24 uintptr_t;
#define INTPTR_MIN INT24_MIN
#define INTPTR_MAX INT24_MAX
#define UINTPTR_MAX UINT24_MAX
#define INTPTR_WIDTH 24
#define UINTPTR_WIDTH 24
#else
typedef int intptr_t;
typedef unsigned int uintptr_t;
#define INTPTR_MIN INT16_MIN
#define INTPTR_MAX INT16_MAX
#define UINTPTR_MAX UINT16_MAX
#define INTPTR_WIDTH 16
#define UINTPTR_WIDTH 16
#endif

typedef int8_t int_least8_t;
typedef uint8_t uint_least8_t;
#define INT_LEAST8_MIN INT8_MIN
#define INT_LEAST8_MAX INT8_MAX
#define UINT_LEAST8_MAX UINT8_MAX
#define INT_LEAST8_WIDTH INT8_WIDTH
#define UINT_LEAST8_WIDTH UINT8_WIDTH
typedef int8_t int_fast8_t;
typedef uint8_t uint_fast8_t;
#define INT_FAST8_MIN INT8_MIN
#define INT_FAST8_MAX INT8_MAX
#define UINT_FAST8_MAX UINT8_MAX
#define INT_FAST8_WIDTH INT8_WIDTH
#define UINT_FAST8_WIDTH UINT8_WIDTH
#define INT8_C(x) x
#define UINT8_C(x) x

typedef int16_t int_least16_t;
typedef uint16_t uint_least16_t;
#define INT_LEAST16_MIN INT16_MIN
#define INT_LEAST16_MAX INT16_MAX
#define UINT_LEAST16_MAX UINT16_MAX
#define INT_LEAST16_WIDTH INT16_WIDTH
#define UINT_LEAST16_WIDTH UINT16_WIDTH
typedef int16_t int_fast16_t;
typedef uint16_t uint_fast16_t;
#define INT_FAST16_MIN INT16_MIN
#define INT_FAST16_MAX INT16_MAX
#define UINT_FAST16_MAX UINT16_MAX
#define INT_FAST16_WIDTH INT16_WIDTH
#define UINT_FAST16_WIDTH UINT16_WIDTH
#define INT16_C(x) x
#define UINT16_C(x) x##U

typedef int32_t int_least32_t;
typedef uint32_t uint_least32_t;
#define INT_LEAST32_MIN INT32_MIN
#define INT_LEAST32_MAX INT32_MAX
#define UINT_LEAST32_MAX UINT32_MAX
#define INT_LEAST32_WIDTH INT32_WIDTH
#define UINT_LEAST32_WIDTH UINT32_WIDTH
typedef int32_t int_fast32_t;
typedef uint32_t uint_fast32_t;
#define INT_FAST32_MIN INT32_MIN
#define INT_FAST32_MAX INT32_MAX
#define UINT_FAST32_MAX UINT32_MAX
#define INT_FAST32_WIDTH INT32_WIDTH
#define UINT_FAST32_WIDTH UINT32_WIDTH
#define INT32_C(x) x##L
#define UINT32_C(x) x##UL

#define SIG_ATOMIC_MIN 0
#define SIG_ATOMIC_MAX 255
#define WCHAR_MIN 0U
#define WCHAR_MAX UINT16_MAX
#define WINT_MIN 0U
#define WINT_MAX UINT16_MAX

typedef long long int64_t;
typedef unsigned long long uint64_t;
typedef int64_t int_least64_t;
typedef uint64_t uint_least64_t;
typedef int64_t int_fast64_t;
typedef uint64_t uint_fast64_t;
typedef int64_t intmax_t;
typedef uint64_t uintmax_t;
#define INT64_MIN (-9223372036854775807LL - 1LL)
#define INT64_MAX 9223372036854775807LL
#define UINT64_MAX 18446744073709551615ULL
#define INT64_WIDTH 64
#define UINT64_WIDTH 64
#define INT64_C(x) x##LL
#define UINT64_C(x) x##ULL
#define INTMAX_C(x) x##LL
#define UINTMAX_C(x) x##ULL
#define INTMAX_MIN INT64_MIN
#define INTMAX_MAX INT64_MAX
#define UINTMAX_MAX UINT64_MAX
#define INTMAX_WIDTH 64
#define UINTMAX_WIDTH 64
#define INT_LEAST64_MIN INT64_MIN
#define INT_LEAST64_MAX INT64_MAX
#define UINT_LEAST64_MAX UINT64_MAX
#define INT_LEAST64_WIDTH 64
#define UINT_LEAST64_WIDTH 64
#define INT_FAST64_MIN INT64_MIN
#define INT_FAST64_MAX INT64_MAX
#define UINT_FAST64_MAX UINT64_MAX
#define INT_FAST64_WIDTH 64
#define UINT_FAST64_WIDTH 64

typedef __int24 int24_t;
typedef unsigned __int24 uint24_t;
#define INT24_MIN (-INT24_MAX - 1)
#ifdef __DJNZ51_CLANG_H
/* The analysis prelude models __int24 as long. */
#define __DJNZ51_LIMIT_CAST(type)
#else
#define __DJNZ51_LIMIT_CAST(type) (type)
#endif
#define INT24_MAX (__DJNZ51_LIMIT_CAST(__int24)8388607L)
#define UINT24_MAX (__DJNZ51_LIMIT_CAST(unsigned __int24)16777215UL)
#define INT24_WIDTH 24
#define UINT24_WIDTH 24
#endif

#endif
