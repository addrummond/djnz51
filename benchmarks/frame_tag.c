// Generated probe. Recognize a frame marker and an erased flash word.
#include <stdint.h>

volatile uint32_t tag;
volatile uint8_t kind;

void main(void) {
    uint32_t value = tag;
    if (value == 0x46524d31UL)
        kind = 1;
    else if (value != 0xffffffffUL)
        kind = 2;
    else
        kind = 0;
}
