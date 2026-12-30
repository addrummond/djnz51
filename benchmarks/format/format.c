/* Portable display-string operations.
   Slots 0 and 14 guard ten digits, a dot, an appended glyph and a NUL. */
#include "format.h"

static unsigned long v;
static unsigned char str[15];
static unsigned char i;
static unsigned char j;
static unsigned char tmp;
static unsigned char more;

static void format_uint32_with_dps(unsigned char dps) {
    str[0] = 0xa5;
    str[14] = 0x5a;
    i = 1;
    more = 1;
    while (more) {
        if (dps) {
            if (i == dps + 1) {
                str[i] = 0x47;
                ++i;
            }
        }
        tmp = v % 10UL;
        v = v / 10UL;
        str[i] = 1 + tmp * 5;
        if (v == 0UL) {
            if (i > dps)
                more = 0;
        }
        ++i;
    }
    str[i] = 0;
    --i;
    j = 1;
    while (j < i) {
        tmp = str[j];
        str[j] = str[i];
        str[i] = tmp;
        ++j;
        --i;
    }
}

static void append_char(unsigned char c) {
    i = 1;
    while (str[i])
        ++i;
    str[i] = c;
    ++i;
    str[i] = 0;
}

/* Shift in four bytes, format with 0..9 decimal places, append once.
   Reads use the sample as a slot number, including both guards. */
unsigned char format_request(unsigned char op, unsigned char arg) {
    if (op == 1)
        v = (v << 8) + arg;
    else if (op == 2)
        format_uint32_with_dps(arg);
    else if (op == 4)
        append_char(arg);
    else
        return str[arg];
    return 0;
}
