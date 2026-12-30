#ifndef __DJNZ51_STDCKDINT_H
#define __DJNZ51_STDCKDINT_H
#define __STDC_VERSION_STDCKDINT_H__ 202311L
#ifdef __clang__
#define ckd_add(r,a,b) __builtin_add_overflow((a),(b),(r))
#define ckd_sub(r,a,b) __builtin_sub_overflow((a),(b),(r))
#define ckd_mul(r,a,b) __builtin_mul_overflow((a),(b),(r))
#else
#define ckd_add(r,a,b) __djnz51_ckd_add((r),(a),(b))
#define ckd_sub(r,a,b) __djnz51_ckd_sub((r),(a),(b))
#define ckd_mul(r,a,b) __djnz51_ckd_mul((r),(a),(b))
#endif
#endif
