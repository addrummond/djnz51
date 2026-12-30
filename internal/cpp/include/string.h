#ifndef __DJNZ51_STRING_H
#define __DJNZ51_STRING_H

#include <stddef.h>

inline size_t strlen(const char *s) {
    size_t n = 0;
    while (s[n]) ++n;
    return n;
}

inline void *memcpy(void *restrict dst, const void *restrict src, size_t n) {
    unsigned char *const d = dst;
    const unsigned char *const s = src;
    for (size_t i = 0; i < n; ++i) d[i] = s[i];
    return dst;
}

inline void *memmove(void *dst, const void *src, size_t n) {
    unsigned char *const d = dst;
    const unsigned char *const s = src;
    if (d < s) {
        for (size_t i = 0; i < n; ++i) d[i] = s[i];
    } else {
        while (n) { --n; d[n] = s[n]; }
    }
    return dst;
}

inline void *memset(void *dst, int value, size_t n) {
    unsigned char *const d = dst;
    for (size_t i = 0; i < n; ++i) d[i] = (unsigned char)value;
    return dst;
}

inline int memcmp(const void *a, const void *b, size_t n) {
    const unsigned char *const x = a;
    const unsigned char *const y = b;
    for (size_t i = 0; i < n; ++i)
        if (x[i] != y[i]) return (int)x[i] - (int)y[i];
    return 0;
}

inline void *memchr(const void *src, int value, size_t n) {
    const unsigned char *const s = src;
    for (size_t i = 0; i < n; ++i)
        if (s[i] == (unsigned char)value) return (void *)(s + i);
    return NULL;
}

inline char *strcpy(char *restrict dst, const char *restrict src) {
    size_t i = 0;
    do { dst[i] = src[i]; } while (src[i++]);
    return dst;
}

inline char *strncpy(char *restrict dst, const char *restrict src, size_t n) {
    size_t i = 0;
    for (; i < n && src[i]; ++i) dst[i] = src[i];
    while (i < n) dst[i++] = 0;
    return dst;
}

inline char *strcat(char *restrict dst, const char *restrict src) {
    strcpy(dst + strlen(dst), src);
    return dst;
}

inline char *strncat(char *restrict dst, const char *restrict src, size_t n) {
    const size_t end = strlen(dst);
    size_t i = 0;
    for (; i < n && src[i]; ++i) dst[end + i] = src[i];
    dst[end + i] = 0;
    return dst;
}

inline int strncmp(const char *a, const char *b, size_t n) {
    for (size_t i = 0; i < n; ++i) {
        if (a[i] != b[i]) return (int)(unsigned char)a[i] - (int)(unsigned char)b[i];
        if (!a[i]) break;
    }
    return 0;
}

inline int strcmp(const char *a, const char *b) {
    return strncmp(a, b, (size_t)-1);
}

inline char *strchr(const char *s, int c) {
    for (size_t i = 0; ; ++i) {
        if (s[i] == (char)c) return (char *)(s + i);
        if (!s[i]) return NULL;
    }
}

inline char *strrchr(const char *s, int c) {
    size_t i = strlen(s);
    do {
        if (s[i] == (char)c) return (char *)(s + i);
    } while (i--);
    return NULL;
}

inline size_t strspn(const char *s, const char *accept) {
    size_t i = 0;
    while (s[i] && strchr(accept, s[i])) ++i;
    return i;
}

inline size_t strcspn(const char *s, const char *reject) {
    size_t i = 0;
    while (s[i] && !strchr(reject, s[i])) ++i;
    return i;
}

inline char *strpbrk(const char *s, const char *accept) {
    const size_t i = strcspn(s, accept);
    if (s[i]) return (char *)(s + i);
    return NULL;
}

inline char *strstr(const char *s, const char *needle) {
    const size_t n = strlen(needle);
    for (size_t i = 0; ; ++i) {
        if (strncmp(s + i, needle, n) == 0) return (char *)(s + i);
        if (!s[i]) return NULL;
    }
}

#endif
