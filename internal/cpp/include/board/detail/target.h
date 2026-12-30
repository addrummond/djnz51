#ifndef BOARD_TARGET_H
#define BOARD_TARGET_H
#ifdef __EFM8SB1__
#include <board/detail/efm8sb1.h>
#else
#error Unsupported board configuration target
#endif
#endif
