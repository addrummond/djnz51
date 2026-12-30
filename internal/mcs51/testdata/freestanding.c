// C11 sections 4 and 6.10.8. This file uses only the nine required headers.
#include <stdarg.h>
#include <float.h>
#include <iso646.h>
#include <stdint.h>
#include <stdalign.h>
#include <limits.h>
#include <stdnoreturn.h>
#include <stddef.h>
#include <stdbool.h>

#if __STDC__ != 1 || __STDC_VERSION__ != 201112L || !defined(__STDC_HOSTED__) || __STDC_HOSTED__
#error unexpected baseline
#endif
#if !defined(__FILE__) || !defined(__LINE__) || !defined(__DATE__) || !defined(__TIME__)
#error missing predefined macro
#endif
#if __STDC_NO_COMPLEX__ != 1 || __STDC_NO_THREADS__ != 1 || defined(__STDC_NO_VLA__) || defined(__STDC_NO_ATOMICS__)
#error unexpected optional features in an ordinary build
#endif
#if __alignas_is_defined != 1 || __alignof_is_defined != 1 || __bool_true_false_are_defined != 1
#error missing header feature macros
#endif
#if CHAR_BIT != 8 || MB_LEN_MAX < 1 || CHAR_MIN != 0 || CHAR_MAX != UCHAR_MAX
#error invalid character limits
#endif
#if SIG_ATOMIC_MIN != 0 || SIG_ATOMIC_MAX != 255 || WINT_MIN != 0 || WINT_MAX != 65535
#error invalid library limits
#endif
#if FLT_RADIX != 2 || FLT_ROUNDS != 1 || FLT_EVAL_METHOD != 0 || DECIMAL_DIG != 14
#error unexpected floating-point model
#endif
#define CHECK(x) _Static_assert((x), #x)
#define IS(x,T) _Generic((x),T:1,default:0)
CHECK(IS(__STDC_VERSION__,long));
CHECK(IS(true,int) && IS(false,int) && true == 1 && false == 0);
CHECK(IS((bool)1,_Bool));
CHECK(IS(sizeof(int),size_t) && IS(alignof(int),size_t));
CHECK(alignof(max_align_t) == 1);
CHECK(IS(SIZE_MAX,size_t) && SIZE_MAX == 65535U);
CHECK(IS(WCHAR_MIN,wchar_t) && IS(WCHAR_MAX,wchar_t) && WCHAR_MAX == UINT16_MAX);
CHECK(IS(WINT_MIN,unsigned int) && IS(WINT_MAX,unsigned int));
CHECK(IS(SIG_ATOMIC_MIN,int) && IS(SIG_ATOMIC_MAX,int));
CHECK(IS(PTRDIFF_MIN,ptrdiff_t) && IS(PTRDIFF_MAX,ptrdiff_t));
CHECK(IS(INTPTR_MIN,intptr_t) && IS(INTPTR_MAX,intptr_t) && IS(UINTPTR_MAX,uintptr_t));
CHECK(sizeof(uintptr_t)==sizeof(void *) && sizeof(intptr_t)==sizeof(void *));
CHECK(INTMAX_MIN==INT64_MIN && INTMAX_MAX==INT64_MAX && UINTMAX_MAX==UINT64_MAX);
CHECK(IS(INTMAX_C(1),intmax_t) && IS(UINTMAX_C(1),uintmax_t));
#define RANGE(S,U,T,V,M) CHECK(IS(S##_MIN,T) && IS(S##_MAX,T) && IS(U##_MAX,V) && S##_MIN == -(M)-1 && S##_MAX == (M) && U##_MAX == (M)*2ULL+1)
RANGE(SCHAR,UCHAR,int,int,127);
RANGE(SHRT,USHRT,int,unsigned int,32767);
RANGE(INT,UINT,int,unsigned int,32767);
RANGE(LONG,ULONG,long,unsigned long,2147483647L);
RANGE(LLONG,ULLONG,long long,unsigned long long,9223372036854775807LL);
#define WIDTH(N,T,V,M) \
 RANGE(INT##N,UINT##N,T,V,M); \
 RANGE(INT_LEAST##N,UINT_LEAST##N,T,V,M); \
 RANGE(INT_FAST##N,UINT_FAST##N,T,V,M); \
 CHECK(IS(INT##N##_C(1),T) && IS(UINT##N##_C(1),V)); \
 CHECK(sizeof(int##N##_t)*CHAR_BIT==N && sizeof(uint##N##_t)*CHAR_BIT==N); \
 CHECK(IS((int_least##N##_t)0,int##N##_t) && IS((uint_least##N##_t)0,uint##N##_t)); \
 CHECK(IS((int_fast##N##_t)0,int##N##_t) && IS((uint_fast##N##_t)0,uint##N##_t))
WIDTH(8,int,int,127);
WIDTH(16,int,unsigned int,32767);
WIDTH(32,long,unsigned long,2147483647L);
WIDTH(64,long long,unsigned long long,9223372036854775807LL);
#define REAL(P,T,B,D,R) \
 CHECK(P##_MANT_DIG==B && P##_DIG==D && P##_DECIMAL_DIG==R); \
 CHECK(P##_MIN_EXP==-125 && P##_MAX_EXP==128 && P##_MIN_10_EXP==-37 && P##_MAX_10_EXP==38); \
 CHECK(P##_HAS_SUBNORM==1 && IS(P##_MIN,T) && IS(P##_MAX,T) && IS(P##_TRUE_MIN,T) && IS(P##_EPSILON,T))
REAL(FLT,float,24,6,9);
REAL(DBL,double,40,11,14);
REAL(LDBL,long double,40,11,14);
struct S { unsigned char a; int b; };
CHECK(IS(offsetof(struct S,b),size_t) && offsetof(struct S,b)==1);
noreturn void stop(void) { for (;;) {} }
static int sum(int n, ...) {
    va_list a,b;
    va_start(a,n);
    va_copy(b,a);
    int x=va_arg(a,int);
    int y=va_arg(b,int);
    va_end(b);
    va_end(a);
    return x+y;
}
alignas(max_align_t) volatile unsigned char output;
void main(void) {
    unsigned x=1;
    x or_eq 2;
    x xor_eq 1;
    x and_eq 2;
    void *p=NULL;
    if (not p and (x bitand 2) and (x bitor 1)==3 and (x xor 1)==3
        and (compl x) not_eq 0 and (false or true))
        output=sum(1,21);
}
