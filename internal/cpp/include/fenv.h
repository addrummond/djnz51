#ifndef __DJNZ51_FENV_H
#define __DJNZ51_FENV_H

// The software environment has a single rounding direction and no
// status flags or traps. The sole saved environment has value zero.
typedef unsigned char fenv_t;
typedef unsigned char fexcept_t;
#define FE_TONEAREST 0
#define FE_ALL_EXCEPT 0
#define FE_DFL_ENV 0
inline int fegetround(void) { return FE_TONEAREST; }
inline int fesetround(int mode) { return mode != FE_TONEAREST; }
inline int feclearexcept(int mask) { return mask != 0; }
inline int feraiseexcept(int mask) { return mask != 0; }
inline int fetestexcept(int mask) { return 0; }
inline int fegetexceptflag(fexcept_t *flags,int mask) { *flags = 0; return mask != 0; }
inline int fesetexceptflag(const fexcept_t *flags,int mask) { return mask != 0; }
inline int fegetenv(fenv_t *env) { *env = 0; return 0; }
inline int feholdexcept(fenv_t *env) { *env = 0; return 0; }
inline int fesetenv(const fenv_t *env) { return 0; }
inline int feupdateenv(const fenv_t *env) { return 0; }

#endif
