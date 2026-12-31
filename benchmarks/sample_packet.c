// Generated probe. Encode a seven-bit sample in the top of a word
// and extract the corresponding field from the received packet.
volatile unsigned outgoing, incoming;
volatile unsigned char sample, decoded;

void main(void) {
    outgoing = (unsigned)sample << 9;
    decoded = incoming >> 9;
}
