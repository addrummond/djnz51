#ifdef ACCESS
volatile unsigned int factor=257u, bias=0u;
#else
#define ACCESS history[i]
#define INPUT (x * 257u)
#endif

volatile unsigned char command, sample, response;
static unsigned char request;
unsigned int history[4], result;
unsigned int mix(unsigned int x, unsigned int y);

void main(void) {
    unsigned int x;
    unsigned char i;
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request == 2) {
            response = result >> 8;
        } else {
            x = sample;
            i = x & 3u;
            result = mix(INPUT, ACCESS);
            ACCESS = result;
            response = result;
        }
    }
}
