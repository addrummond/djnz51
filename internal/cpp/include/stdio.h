#ifndef __DJNZ51_STDIO_H
#define __DJNZ51_STDIO_H

#include <stddef.h>
#include <stdarg.h>

#define EOF (-1)

// Firmware binds each used transport with [[djnz51::putchar]] or [[djnz51::getchar]].
int putchar(int);
int getchar(void);

#if defined(__DJNZ51_SEMIHOSTING) || defined(__DJNZ51_C2D)
typedef struct __djnz51_file FILE;
#define stdout ((FILE *)1)
#ifdef __DJNZ51_SEMIHOSTING
void __c2_flush(void);
#endif
inline int fflush(FILE *stream) {
    (void)stream;
#ifdef __DJNZ51_SEMIHOSTING
    __c2_flush();
#endif
    return 0;
}
#endif

inline int puts(const char *s) {
    while (*s)
        if (putchar((unsigned char)*s++) == EOF) return EOF;
    return putchar('\n');
}

// Instantiate separate sinks so buffer formatting never needs a UART.
#include <djnz51/format.h>
#define __DJNZ51_BUFFER
#include <djnz51/format.h>
#undef __DJNZ51_BUFFER
#define __DJNZ51_FIXED
#include <djnz51/format.h>
#undef __DJNZ51_FIXED

inline int snprintf(char *dst, size_t capacity, const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    const int result = vsnprintf(dst, capacity, fmt, args);
    va_end(args);
    return result;
}

inline int vsprintf(char *dst, const char *fmt, va_list args) {
    return vsnprintf(dst, (size_t)-1, fmt, args);
}

inline int sprintf(char *dst, const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    const int result = vsprintf(dst, fmt, args);
    va_end(args);
    return result;
}

inline int printf(const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    const int result = vprintf(fmt, args);
    va_end(args);
    return result;
}

#endif
