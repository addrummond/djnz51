// On LB12F64E, -recursion-stack=512 fits sum(256) exactly.
// Each suspended caller needs the two bytes of n after the call.
volatile unsigned input = 256;
volatile unsigned result;

unsigned sum(unsigned n) {
    if (n == 0) return 0;
    return sum(n - 1) + n;
}

void main(void) {
    result = sum(input);
    for (;;) {}
}
