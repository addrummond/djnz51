#ifndef DJNZ51_H_INCLUDED
#define DJNZ51_H_INCLUDED

#ifdef __DJNZ51__
#define djnz51_metadata(...) __djnz51_metadata(__VA_ARGS__)
#define djnz51_consteval_assert(...) __djnz51_consteval_assert(__VA_ARGS__)
#else
#define djnz51_metadata(...) ((void)0)
#define djnz51_consteval_assert(...) ((void)0)
#endif

#define nop __djnz51_nop

#endif
