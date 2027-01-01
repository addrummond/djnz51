// Included by stdio.h for the console, bounded buffers and literal
// fixed-point formats. Each sink counts bytes even when the buffer fills.
#ifdef __DJNZ51_BUFFER
#define __DJNZ51_EMIT(ch) do { const unsigned char byte_out = (ch); if (count < limit) dst[count] = byte_out; ++count; } while (0)
#else
#define __DJNZ51_EMIT(ch) do { if (putchar(ch) == EOF) return EOF; ++count; } while (0)
#endif

#ifndef __DJNZ51_FIXED
// The checker restricts this path to text and decimal int conversions.
#ifdef __DJNZ51_BUFFER
[[djnz51::private]] int __decimal_sprintf(char *dst, const char *fmt, ...) {
    const unsigned limit = (unsigned)-1;
#else
[[djnz51::private]] int __decimal_printf(const char *fmt, ...) {
#endif
    va_list args;
    va_start(args, fmt);
    unsigned count = 0;
    while (*fmt) {
        const unsigned char c = *fmt++;
        if (c != '%') {
            __DJNZ51_EMIT(c);
            continue;
        }
        unsigned magnitude;
        if (*fmt++ == 'u') {
            magnitude = va_arg(args, unsigned);
        } else {
            const int n = va_arg(args, int);
            magnitude = (unsigned)n;
            if (n < 0) {
                __DJNZ51_EMIT('-');
                magnitude = 0U - magnitude;
            }
        }
        unsigned char digits[5], used = 0;
        do {
            digits[used++] = '0' + magnitude % 10;
            magnitude /= 10;
        } while (magnitude);
        while (used) __DJNZ51_EMIT(digits[--used]);
    }
    va_end(args);
#ifdef __DJNZ51_BUFFER
    dst[count] = 0;
#endif
    return count;
}

#ifdef __DJNZ51_BUFFER
[[djnz51::private]] inline int __buffer_real(double value, unsigned char fmt, int precision, char *dst, unsigned limit, unsigned char width, unsigned char pad) {
#else
[[djnz51::private]] inline int __print_real(double value, unsigned char fmt, int precision, unsigned char width, unsigned char pad) {
#endif
    union { double number; unsigned char bytes[6]; } bits;
    bits.number = value;
    int count = 0;
    const unsigned char upper = fmt < 'a';
    fmt |= 32;
    const unsigned char negative = bits.bytes[5] >> 7;
    unsigned char exponent = (bits.bytes[5] << 1) | (bits.bytes[4] >> 7);
    bits.bytes[4] &= 127;
    unsigned char nonzero = 0;
    for (unsigned char i = 0; i < 5; ++i) nonzero |= bits.bytes[i];
    if (exponent == 255) {
        if (pad) while (width > 3 + negative) { __DJNZ51_EMIT(' '); --width; }
        if (negative) __DJNZ51_EMIT('-');
        const char *s = nonzero ? "nan" : "inf";
        while (*s) {
            __DJNZ51_EMIT(*s - (upper ? 32 : 0));
            ++s;
        }
        if (!pad) while (count < width) __DJNZ51_EMIT(' ');
        return count;
    }
    if (exponent) bits.bytes[4] |= 128;
    else if (nonzero) exponent = 1;

    // The exact decimal coefficient is at most (2^40-1)*5^165,
    // or 128 digits. Keep the least significant digit first.
    unsigned char digits[129];
    int top = 0, point = 0, power = 0;
    const unsigned char hex = fmt == 'a';
    const unsigned char radix = hex ? 16 : 10;
    unsigned char trim = 0;
    if (hex) {
        power = exponent ? (int)exponent - 127 : 0;
        // Shift the 39 fraction bits left once for ten full nibbles.
        unsigned char carry = 0;
        for (unsigned char i = 0; i < 5; ++i) {
            const unsigned char b = bits.bytes[i];
            digits[2*i] = ((b << 1) & 15) | carry;
            digits[2*i+1] = (b >> 3) & 15;
            carry = b >> 7;
        }
        digits[10] = carry;
        top = point = 10;
        if (precision < 0) { precision = 10; trim = 1; }
    } else
    {
        digits[0] = 0;
        if (exponent) {
            // Accumulate the significand, then scale by 2^e. Each
            // division by two is a multiply by five and a decimal shift.
            int e = (int)exponent - 166;
            // Cancel powers of two first. Promoted floats have at
            // least 16 trailing zero bits in the significand.
            int low = 0;
            while (e < 0 && !(bits.bytes[low >> 3] & (1 << (low & 7)))) {
                ++low;
                ++e;
            }
            point = e < 0 ? -e : 0;
            const int steps = e < 0 ? point : e;
            for (int bit = 39; bit >= low - steps; --bit) {
                unsigned char carry = 0;
                unsigned char factor = 2;
                if (bit >= low) carry = (bits.bytes[bit >> 3] >> (bit & 7)) & 1;
                else if (e < 0) factor = 5;
                for (unsigned char j = 0; j <= top; ++j) {
                    const unsigned char d = digits[j] * factor + carry;
                    digits[j] = d % 10;
                    carry = d / 10;
                }
                if (carry) digits[++top] = carry;
            }
        }
        if (precision < 0) precision = 6;
        if (fmt == 'g' && !precision) precision = 1;
    }

    // Round once to nearest, ties to even, before choosing the %g style.
    const int cut = fmt == 'g' ? top + 1 - precision :
              fmt == 'e' ? top - precision : point - precision;
    if (cut > 0 && cut <= top + 1) {
        const unsigned char guard = digits[cut-1];
        unsigned char roundUpOnTie = cut <= top && (digits[cut] & 1);
        for (int j = 0; j < cut-1; ++j) {
            roundUpOnTie |= digits[j];
            digits[j] = 0;
        }
        digits[cut-1] = 0;
        if (guard * 2 > radix || (guard * 2 == radix && roundUpOnTie)) {
            int j = cut;
            while (j <= top && digits[j] == radix-1) digits[j++] = 0;
            if (j > top) digits[++top] = 1;
            else ++digits[j];
        }
    } else if (cut > top + 1) {
        digits[0] = 0;
        top = 0;
    }

    if (fmt == 'g') {
        const int scale = top - point;
        trim = 1;
        if (scale < -4 || scale >= precision) {
            fmt = 'e';
            --precision;
        } else {
            fmt = 'f';
            precision -= scale + 1;
        }
    }
    if (fmt == 'e') {
        power = top - point;
        point = top;
    }
    int end = point - precision;
    if (trim) {
        if (end < 0) end = 0;
        while (end < point && digits[end] == 0) ++end;
    }
    int size = negative + (top > point ? top : point) - end + 1 + (end < point);
    if (hex || fmt == 'e') {
        const int e = power < 0 ? -power : power;
        size += 3 + (!hex || e >= 10) + (e >= 100) + 2*hex;
    }
    if (pad == ' ') while (size < width) { __DJNZ51_EMIT(' '); ++size; }
    if (negative) __DJNZ51_EMIT('-');
    if (hex) {
        __DJNZ51_EMIT('0');
        __DJNZ51_EMIT(upper ? 'X' : 'x');
    }
    if (pad == '0') while (size < width) { __DJNZ51_EMIT('0'); ++size; }
    for (int i = top > point ? top : point; i >= end; --i) {
        if (i == point-1) __DJNZ51_EMIT('.');
        const unsigned char d = i < 0 || i > top ? 0 : digits[i];
        __DJNZ51_EMIT(d < 10 ? '0' + d : (upper ? 'A' : 'a') + d - 10);
    }
    if (hex || fmt == 'e') {
        __DJNZ51_EMIT((hex ? 'p' : 'e') - (upper ? 32 : 0));
        __DJNZ51_EMIT(power < 0 ? '-' : '+');
        if (power < 0) power = -power;
        if (power >= 100) __DJNZ51_EMIT('1');
        if (!hex || power >= 10) __DJNZ51_EMIT('0' + power / 10 % 10);
        __DJNZ51_EMIT('0' + power % 10);
    }
    if (!pad) while (size < width) { __DJNZ51_EMIT(' '); ++size; }
    return count;
}
#endif
#ifdef __DJNZ51_FIXED
// Compute the exact decimal coefficient from the significand, then
// round once. The largest coefficient has 128 digits. Its decimal
// point can lie as far as 165 places from the least significant digit.
[[djnz51::private]] int __fixed_real(double value, unsigned char precision) {
    union { double number; unsigned char b[6]; } u;
    u.number = value;
    int count = 0;
    if (u.b[5] & 128) __DJNZ51_EMIT('-');
    unsigned char exp = (u.b[5] << 1) | (u.b[4] >> 7);
    u.b[4] &= 127;
    if (exp == 255) {
        static const char names[] = "infnan";
        unsigned char start = 0;
        for (unsigned char i = 0; i < 5; ++i)
            if (u.b[i]) start = 3;
        for (unsigned char i = 0; i < 3; ++i)
            __DJNZ51_EMIT(names[start+i]);
        return count;
    }
    if (exp) u.b[4] |= 128;
    else exp = 1;

    unsigned char digits[129], n = 1, point = 0;
    digits[0] = 0;
    unsigned char low = 0;
    while (exp <= 158 && low < 5 && !u.b[low]) {
        ++low;
        exp += 8;
    }
    unsigned char steps;
    if (exp < 166) steps = point = 166 - exp;
    else steps = exp - 166;
    unsigned char bits = 40;
    low *= 8;
    while (bits > low || steps) {
        unsigned char factor = 2, carry = 0;
        if (bits > low) {
            --bits;
            carry = (u.b[bits >> 3] >> (bits & 7)) & 1;
        } else {
            if (point) factor = 5;
            --steps;
        }
        for (unsigned char j = 0; j < n; ++j) {
            const unsigned char d = digits[j] * factor + carry;
            digits[j] = d % 10;
            carry = d / 10;
        }
        if (carry) digits[n++] = carry;
    }
    if (point > precision) {
        unsigned char cut = point - precision;
        if (cut > n) n = 0;
        else {
            // A sentinel absorbs any carry beyond the leading digit.
            digits[n] = 0;
            unsigned char sticky = digits[cut] & 1;
            unsigned char i = cut;
            const unsigned char guard = digits[--i];
            while (i) sticky |= digits[--i];
            if (guard > 5 || (guard == 5 && sticky)) {
                while (digits[cut] == 9) digits[cut++] = 0;
                ++digits[cut];
                if (cut == n) ++n;
            }
        }
    }
    if (n <= point) __DJNZ51_EMIT('0');
    while (n > point) __DJNZ51_EMIT('0' + digits[--n]);
    if (precision) __DJNZ51_EMIT('.');
    while (precision--) {
        unsigned char d = 0;
        if (point && --point < n) d = digits[point];
        __DJNZ51_EMIT('0' + d);
    }
    return count;
}

// Only %x and %X, optionally zero padded. Emit high nibbles first.
[[djnz51::private]] int __hex_printf(const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    unsigned count = 0;
    while (*fmt) {
        const unsigned char c = *fmt++;
        if (c != '%') {
            __DJNZ51_EMIT(c);
            continue;
        }
        unsigned char width = 0;
        while (*fmt >= '0' && *fmt <= '9') width = width * 10 + (*fmt++ - '0');
        const unsigned char letter = *fmt++ == 'X' ? 'A' : 'a';
        unsigned value = va_arg(args, unsigned);
        while (width > 4) { __DJNZ51_EMIT('0'); --width; }
        unsigned char remaining = 4;
        while (remaining > 1 && remaining > width && value < 0x1000U) {
            value <<= 4;
            --remaining;
        }
        do {
            const unsigned char d = value >> 12;
            __DJNZ51_EMIT(d < 10 ? '0' + d : letter + d - 10);
            value <<= 4;
        } while (--remaining);
    }
    va_end(args);
    return count;
}

// The checker has validated every conversion and precision in this literal.
[[djnz51::private]] int __fixed_printf(const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    int count = 0;
    while (*fmt) {
        const unsigned char c = *fmt++;
        if (c == '%') {
            const unsigned char precision = *fmt++;
            const int written = __fixed_real(va_arg(args, double), precision);
            if (written < 0) return EOF;
            count += written;
        } else __DJNZ51_EMIT(c);
    }
    va_end(args);
    return count;
}
#else
#ifdef __DJNZ51_BUFFER
[[djnz51::private]] inline int __buffer_format(char *dst, unsigned limit, const char *fmt, va_list args) {
#else
inline int vprintf(const char *fmt, va_list args) {
#endif
    unsigned count = 0;
    while (*fmt) {
        unsigned char c = *fmt++;
        if (c == '%') {
            unsigned char pad = ' ';
            while (*fmt == '0' || *fmt == '-') {
                if (*fmt == '-') pad = 0;
                else if (pad) pad = '0';
                ++fmt;
            }
            unsigned width = 0;
            while (*fmt >= '0' && *fmt <= '9') {
                width = width * 10 + (*fmt++ - '0');
                if (width > 255) return EOF;
            }
            int precision = -1;
            if (*fmt == '.') {
                ++fmt;
                precision = 0;
                while (*fmt >= '0' && *fmt <= '9') {
                    precision = precision * 10 + (*fmt++ - '0');
                    if (precision > 255) return EOF;
                }
            }
            const unsigned char length = *fmt;
            if (length == 'l' || length == 'L') ++fmt;
            const unsigned char real = *fmt | 32;
            if (real == 'f' || real == 'e' || real == 'g' || real == 'a') {
                double v;
                if (length == 'L') v = va_arg(args, long double);
                else v = va_arg(args, double);
#ifdef __DJNZ51_BUFFER
                const unsigned offset = count < limit ? count : limit;
                const int written = __buffer_real(v, *fmt++, precision, offset ? dst + offset : dst, limit-offset, width, pad);
#else
                const int written = __print_real(v, *fmt++, precision, width, pad);
#endif
                if (written < 0) return EOF;
                count += written;
                continue;
            }
            if (length == 'L') return EOF;
            const int wide = length == 'l';
            c = *fmt++;
            if (!wide && c == 's') {
                const char *const s = va_arg(args, const char *);
                // Only leading padding needs a lookahead, bounded by the field width.
                if (pad && width) {
                    unsigned n = 0;
                    while (n < width && n < (unsigned)precision && s[n]) ++n;
                    while (width > n) { __DJNZ51_EMIT(' '); --width; }
                }
                unsigned i = 0;
                while ((precision < 0 || i < (unsigned)precision) && (c = (unsigned char)s[i])) {
                    __DJNZ51_EMIT(c);
                    ++i;
                }
                if (!pad) while (width > i) { __DJNZ51_EMIT(' '); --width; }
                continue;
            }
            if (c == 'd' || c == 'i' || c == 'u' || c == 'x' || c == 'X' || c == 'o') {
                unsigned long value;
                unsigned char negative = 0;
                if (c == 'd' || c == 'i') {
                    const long n = wide ? va_arg(args, long) : va_arg(args, int);
                    value = (unsigned long)n;
                    if (n < 0) { negative = 1; value = 0UL - value; }
                } else {
                    value = wide ? va_arg(args, unsigned long) : va_arg(args, unsigned);
                }
                const unsigned char base = c == 'o' ? 8 : (c == 'x' || c == 'X') ? 16 : 10;
                char digits[11];
                unsigned char len = 0;
                if (value || precision != 0) do {
                    const unsigned char d = value % base;
                    digits[len++] = d < 10 ? '0' + d : (c == 'X' ? 'A' : 'a') + d - 10;
                    value /= base;
                } while (value);
                if (precision >= 0 && pad) pad = ' ';
                const int size = negative + (precision > len ? precision : len);
                if (pad == ' ') while (width > size) { __DJNZ51_EMIT(' '); --width; }
                if (negative) __DJNZ51_EMIT('-');
                if (pad == '0') while (width > size) { __DJNZ51_EMIT('0'); --width; }
                while (precision > len) { __DJNZ51_EMIT('0'); --precision; }
                while (len) { --len; __DJNZ51_EMIT(digits[len]); }
                while (width > size) { __DJNZ51_EMIT(' '); --width; }
                continue;
            }
            if (wide || precision >= 0) return EOF;
            if (c == 'c') c = va_arg(args, int);
            else if (c != '%') return EOF;
            if (pad) while (width > 1) { __DJNZ51_EMIT(' '); --width; }
            __DJNZ51_EMIT(c);
            while (width > 1) { __DJNZ51_EMIT(' '); --width; }
        } else __DJNZ51_EMIT(c);
    }
    return count;
}
#ifdef __DJNZ51_BUFFER
inline int vsnprintf(char *dst, size_t capacity, const char *fmt, va_list args) {
    const unsigned limit = capacity ? capacity - 1 : 0;
    const int n = __buffer_format(dst, limit, fmt, args);
    if (capacity) dst[n < 0 ? 0 : (unsigned)n < limit ? (unsigned)n : limit] = 0;
    return n;
}
#endif
#endif
#undef __DJNZ51_EMIT
