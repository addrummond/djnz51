#ifndef __DJNZ51_DEVICE_H
#define __DJNZ51_DEVICE_H
#ifdef __EFM8SB1__
#include <efm8sb1.h>
#elif defined(__EFM8BB3__)
#include <efm8bb3.h>
#elif defined(__EFM8LB1__)
#include <efm8lb1.h>
#elif defined(__EFM8UB1__)
#include <efm8ub1.h>
#elif defined(__EFM8UB2__)
#include <efm8ub2.h>
#else
#error No peripheral header for this target
#endif
#endif
