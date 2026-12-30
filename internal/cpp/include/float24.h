#ifndef __DJNZ51_FLOAT24_H
#define __DJNZ51_FLOAT24_H

#include <float.h>

typedef __float24 float24_t;
#define FLT24_DECIMAL_DIG 6
#define FLT24_DIG 4
#define FLT24_MANT_DIG 16
#define FLT24_MIN_EXP FLT_MIN_EXP
#define FLT24_MAX_EXP FLT_MAX_EXP
#define FLT24_MIN_10_EXP FLT_MIN_10_EXP
#define FLT24_MAX_10_EXP FLT_MAX_10_EXP
#define FLT24_HAS_SUBNORM 1
#define FLT24_MIN ((__float24)FLT_MIN)
#define FLT24_TRUE_MIN __DJNZ51_FLT24_TRUE_MIN
#define FLT24_MAX ((__float24)0x1.fffep127f)
#define FLT24_EPSILON ((__float24)0x1p-15f)
#endif
