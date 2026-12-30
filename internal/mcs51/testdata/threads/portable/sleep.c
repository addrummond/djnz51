#include "check.h"
#ifdef __DJNZ51__
static int calls;
int timespec_get(struct timespec *now, int base) {
    now->tv_sec = 10;
    now->tv_nsec = 1000000L * ++calls;
    return base;
}
#endif
static int test(void) {
    struct timespec d = {0, 2000000L}, start, end;
    CHECK(timespec_get(&start, TIME_UTC) == TIME_UTC);
    CHECK(thrd_sleep(&d, 0) == 0);
    CHECK(timespec_get(&end, TIME_UTC) == TIME_UTC);
    CHECK(end.tv_sec > start.tv_sec + 1 ||
          (end.tv_sec == start.tv_sec + 1 &&
           end.tv_nsec + 1000000000L - start.tv_nsec >= d.tv_nsec) ||
          (end.tv_sec == start.tv_sec && end.tv_nsec - start.tv_nsec >= d.tv_nsec));
    return 0;
}
