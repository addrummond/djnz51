// The mailbox is a length byte immediately followed by the pending bytes.
// The trap function stays out of line so every producer shares one PC.
[[djnz51::idata]] volatile unsigned char __c2_output[CAPACITY + 1];

void __c2_trap(void) { __asm__("NOP"); }

void __c2_flush(void) {
    if (__c2_output[0]) {
        __c2_trap();
        __c2_output[0] = 0;
    }
}

[[djnz51::putchar]] int __c2_putchar(int c) {
    unsigned char n = __c2_output[0];
    if (n >= CAPACITY) return -1;
    ++n;
    __c2_output[n] = c;
    __c2_output[0] = n;
    if ((unsigned char)c == '\n' || n == CAPACITY) __c2_flush();
    return (unsigned char)c;
}
