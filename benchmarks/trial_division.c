#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

static bool is_prime(uint8_t n) {
    for (uint8_t d = 2; d * d <= n; ++d) {
        if (n % d == 0)
            return false;
    }
    return n >= 2;
}

void main(void) {
    for (uint8_t n = 2; n < 100; ++n) {
        if (is_prime(n))
            printf("%d\n", n);
    }

    __halt();
}
