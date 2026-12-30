#include <stdarg.h>
static unsigned int fold(unsigned int tag, ...) {
    va_list ap;
    int a;
    unsigned long long v;
    unsigned int b;
    va_start(ap, tag);
    a = va_arg(ap, int);
    v = va_arg(ap, unsigned long long);
    b = va_arg(ap, unsigned int);
    va_end(ap);
    v += a;
    v ^= (unsigned long long)b << SHIFT;
    v ^= v >> 32;
    return tag + (unsigned int)(v ^ (v >> 16));
}
unsigned int mix(unsigned int x, unsigned int y) {
    unsigned long long v = INITIAL ^ ((unsigned long long)x << 48);
    return fold(x, (unsigned char)y, v, y);
}
