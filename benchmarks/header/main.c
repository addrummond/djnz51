#include "helper.h"

volatile unsigned char input, output;
void other(void);

void main(void) {
    output = helper(input);
    other();
    output = helper(input);
}
