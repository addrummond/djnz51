// First-order low-pass filter, one update per sample.
typedef __float24 real;
volatile unsigned sample;
volatile real filtered;
void main(void) {
    for (;;) {
        real previous = filtered;
        filtered = previous + (real)0.1 * (sample - previous);
    }
}
