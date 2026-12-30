#include "portable/check.h"
static unsigned char calls;
int timespec_get(struct timespec *now, int base) {
    ++calls;
    if (calls > 4)
        return 0;
    now->tv_sec = calls == 1 ? -1 : calls == 2 ? -2 : 0;
    now->tv_nsec = calls == 1 ? 999999999L : calls == 4 ? 1 : 0;
    return base;
}
static int test(void) {
    struct timespec d = {0, 0};
    CHECK(!thrd_sleep(&d, 0) && !calls);
    d.tv_nsec = 2;
    CHECK(!thrd_sleep(&d, 0) && calls == 4);
    CHECK(thrd_sleep(&d, 0) < -1);
    d.tv_nsec = 1000000000L;
    CHECK(thrd_sleep(&d, 0) < -1 && calls == 5);
    return 0;
}
