#include "helper.h"

volatile uint8_t input, output;
void other(void);

void main(void) {
    output = helper(input);
    other();
    output = helper(input);
}
