// Link all four binary32 operations and unsigned integer conversion.
// Volatile inputs keep the expression independent of constant folding.
volatile float x, y, z;
volatile unsigned long n;

void main(void) {
    z = (x - y) * x / y + n;
    for (;;) {}
}
