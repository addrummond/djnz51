// Generated probe. Translate a sector number and a byte offset within
// a 512-byte sector to a 32-bit byte address.
volatile unsigned long sector, address;
volatile unsigned offset;

void main(void) {
    address = sector * 512UL + (offset & 511U);
}
