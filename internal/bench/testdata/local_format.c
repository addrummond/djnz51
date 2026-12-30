/* Display conversion using local loop variables.
   Keep the same guarded display buffer and byte protocol as the portable benchmark. */
#include "format.h"

static unsigned long v;
static unsigned char str[15];

static void format_uint32_with_dps(unsigned char dps) {
    str[0] = 0xa5;
    str[14] = 0x5a;
    unsigned char i;
    for (i = 1; ; ++i) {
        if (dps && i == dps + 1) {
            str[i] = 0x47;
            ++i;
        }
        unsigned char digit = v % 10UL;
        v /= 10UL;
        str[i] = 1 + digit * 5;
        if (v == 0UL && i > dps)
            break;
    }
    ++i;
    str[i] = 0;
    --i;
    for (unsigned char j = 1; j < i; ++j, --i) {
        unsigned char tmp = str[j];
        str[j] = str[i];
        str[i] = tmp;
    }
}

static void append_char(unsigned char c) {
    unsigned char i = 1;
    while (str[i])
        ++i;
    str[i] = c;
    ++i;
    str[i] = 0;
}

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
