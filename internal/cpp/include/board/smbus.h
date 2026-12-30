#ifndef BOARD_SMBUS_H
#define BOARD_SMBUS_H
#include <board/detail/target.h>


enum { SMBUS_OFF, SMBUS_MASTER };
enum { TIMER0_OVERFLOW, TIMER1_OVERFLOW, TIMER2_HIGH, TIMER2_LOW };
struct smbus_config { uint8_t mode, timebase; };

#ifdef __DJNZ51__
#include <device.h>
/* Own the source and controller mode. Preserve timeout and hold options. */
static inline void smbus_start(uint8_t source) {
    SMB0CF = (SMB0CF & ~SMB0CF_SMBCS__BMASK) | SMB0CF_ENSMB__ENABLED |
             SMB0CF_INH__SLAVE_DISABLED | source;
}
#endif
#endif
