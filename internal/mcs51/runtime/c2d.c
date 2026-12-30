// SB1 returns the idle C2D wire to P2.7. Encode each bit as complementary
// low/high durations so the receiver can check both edges without a baud rate.
[[djnz51::sfr(0xa7)]] volatile unsigned char __c2d_page;
[[djnz51::sfr(0xa6)]] volatile unsigned char __c2d_mode;
[[djnz51::sfr(0xe3)]] volatile unsigned char __c2d_xbr;
[[djnz51::sbit(0xa0, 7)]] volatile bool __c2d_pin;

static void __c2d_wait(unsigned char units) {
    do {
        for (volatile unsigned char i = 0; i < C2D_DELAY; ++i) {}
    } while (--units);
}

[[djnz51::putchar]] int __c2d_putchar(int c) {
    const unsigned char page = __c2d_page;
    __c2d_page = 0;
    __c2d_pin = 1;
    __c2d_mode &= 0x7f;
    __c2d_xbr |= 0x40;
    __c2d_page = page;
    __c2d_wait(8);
    __c2d_pin = 0;
    __c2d_wait(8);
    __c2d_pin = 1;
    __c2d_wait(1);
    unsigned char b = c;
    for (unsigned char i = 0; i < 8; ++i) {
        __c2d_pin = 0;
        __c2d_wait((b & 1) ? 3 : 1);
        __c2d_pin = 1;
        __c2d_wait((b & 1) ? 1 : 3);
        b >>= 1;
    }
    __c2d_pin = 0;
    __c2d_wait(1);
    __c2d_pin = 1;
    return (unsigned char)c;
}
