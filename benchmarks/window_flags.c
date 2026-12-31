// Generated probe. Record both threshold alarms from a single sample.
volatile int reading, low, high;
volatile unsigned char below, above;

void main(void) {
    int sample = reading;
    below = sample < low;
    above = sample >= high;
}
