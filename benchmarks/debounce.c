/* Counter-based button debouncing. */
volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char remaining;
static unsigned char request;

static unsigned char is_down(void) {
    if (sample)
        remaining = 10;
    else if (remaining)
        --remaining;
    return remaining != 0;
}

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request == 2) {
            remaining = 0;
            response = 0;
        } else {
            response = is_down();
        }
    }
}
