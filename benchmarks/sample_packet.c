// Generated probe. Encode a seven-bit sample in the top of a word
// and extract the corresponding field from the received packet.
#include <stdint.h>

volatile uint16_t outgoing, incoming;
volatile uint8_t sample, decoded;

void main(void) {
    outgoing = (uint16_t)sample << 9;
    decoded = incoming >> 9;
}
