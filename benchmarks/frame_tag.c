// Generated probe. Recognize a frame marker and an erased flash word.
volatile unsigned long tag;
volatile unsigned char kind;

void main(void) {
    unsigned long value = tag;
    if (value == 0x46524d31UL)
        kind = 1;
    else if (value != 0xffffffffUL)
        kind = 2;
    else
        kind = 0;
}
