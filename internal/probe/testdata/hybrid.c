// Pin-free SB1 breakpoint experiment. One producer, no interrupts.
#include <device.h>
#include <stdio.h>

struct Mailbox {
    uint8_t sequence, limit, length;
    uint8_t text[64];
};
[[djnz51::idata]] volatile struct Mailbox box;

void flush(void) {
    if (!box.length) return;
    ++box.sequence;
    // Set one hardware breakpoint here. Unattached, the buffer is discarded.
    __asm__("NOP");
    box.length = 0;
}

[[djnz51::putchar]] int trace_char(int c) {
    box.text[box.length++] = c;
    if (c == '\n' || box.length == box.limit) flush();
    return c;
}

void main(void) {
    PCA0MD &= (uint8_t)~PCA0MD_WDTE__BMASK;
    box.limit = 1;
    for (;;) {
        // A short line, a long line, an empty line and a partial line.
        printf("%s\n", "ABCDEFGHIJK");
        for (uint8_t i = 12; i < 91; ++i) putchar('A' + (i & 15));
        printf("\n\n");
        for (uint8_t i = 93; i < 128; ++i) putchar('A' + (i & 15));
        flush();
        if (box.limit == 1) box.limit = 8;
        else if (box.limit == 8) box.limit = 32;
        else if (box.limit == 32) box.limit = 64;
        else box.limit = 1;
    }
}
