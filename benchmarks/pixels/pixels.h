#ifndef DJNZ51_PIXELS_H
#define DJNZ51_PIXELS_H

#define PIXEL_SHIFT_MASK 7

unsigned char shift_left(unsigned char v, unsigned char n);
unsigned char shift_right(unsigned char v, unsigned char n);
unsigned char splat(unsigned char x);

#endif
