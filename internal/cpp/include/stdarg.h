#ifndef __DJNZ51_STDARG_H
#define __DJNZ51_STDARG_H

#ifdef __DJNZ51_FAR_POINTERS__
typedef unsigned __int24 __djnz51_va_list;
#else
typedef unsigned int __djnz51_va_list;
#endif
typedef __djnz51_va_list va_list;
#define va_start(...) __djnz51_va_start(__VA_ARGS__)
#define va_arg(ap, type) __djnz51_va_arg(ap, type)
#define va_copy(dst, src) __djnz51_va_copy(dst, src)
#define va_end(ap) __djnz51_va_end(ap)

#endif
