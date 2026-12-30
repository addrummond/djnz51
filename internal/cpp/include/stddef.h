#ifndef __DJNZ51_STDDEF_H
#define __DJNZ51_STDDEF_H

typedef unsigned int size_t;
typedef __int24 ptrdiff_t;
#ifdef __DJNZ51__
typedef unsigned int wchar_t;
typedef unsigned char max_align_t;
#endif
#ifndef NULL
#define NULL 0
#endif
#define offsetof(type, member) __djnz51_offsetof(type, member)

#endif
