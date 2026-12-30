#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

bool composite[100];

void main(void) {
    for (uint8_t i = 2; i < 100; ++i) {
        if (composite[i])
            continue;

        printf("%d\n", i);

        // Cross out every multiple of i starting at 2*i.
        for (uint8_t j = i + i; j < 100; j += i)
            composite[j] = true;
    }

    for (;;) {}
}
