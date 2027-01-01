// Generated probe. Translate a sector number and a byte offset within
// a 512-byte sector to a 32-bit byte address.
#include <stdint.h>

volatile uint32_t sector, address;
volatile uint16_t offset;

void main(void) {
    address = sector * 512UL + (offset & 511U);
}
