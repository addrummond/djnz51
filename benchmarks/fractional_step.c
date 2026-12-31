// Generated probe. Split a signed fixed-point motion command into
// complete steps and the signed fraction to carry into the next update.
volatile int motion, steps, residual;

void main(void) {
    int delta = motion;
    steps = delta / 256;
    residual = delta % 256;
}
