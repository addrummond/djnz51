volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
#if WRITES
volatile unsigned char padding;
static unsigned char input;
#define WRITE(n) padding = n;
#endif

void main(void) {
    while (1) {
        if (command == 3) {
            while (1) {}
        } else {
#if WRITES
            input = sample;
#endif
            if (COMPARISON) {
                PADDING
                response = 1;
            } else {
                response = 0;
            }
        }
    }
}
