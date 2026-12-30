#ifndef __DJNZ51_STDARG_H
#define __DJNZ51_STDARG_H
typedef __builtin_va_list va_list;
#if __has_builtin(__builtin_c23_va_start)
#define va_start(...) __builtin_c23_va_start(__VA_ARGS__)
#else
#define va_start(...) __builtin_va_start(__VA_ARGS__)
#endif
#define va_arg(ap, type) __builtin_va_arg(ap, type)
#define va_copy(dst, src) __builtin_va_copy(dst, src)
#define va_end(ap) __builtin_va_end(ap)
#endif
