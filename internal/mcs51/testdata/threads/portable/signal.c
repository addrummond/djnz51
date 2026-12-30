#include "check.h"
#ifdef __DJNZ51__
int timespec_get(struct timespec *now, int base) {
    now->tv_sec = 8;
    now->tv_nsec = 0;
    return base;
}
#endif
static mtx_t m;
static cnd_t event;
static int ready;
static int work(void *p) {
    if (mtx_lock(&m) != thrd_success)
        return 1;
    ready = 1;
    int r = cnd_signal(&event);
    mtx_unlock(&m);
    return r;
}
static int test(void) {
    thrd_t t;
    int r;
    struct timespec until;
    CHECK(timespec_get(&until, TIME_UTC) == TIME_UTC);
    until.tv_sec += 10;
    CHECK(cnd_init(&event) == thrd_success);
    CHECK(mtx_init(&m, mtx_timed) == thrd_success);
    CHECK(mtx_timedlock(&m, &until) == thrd_success);
    CHECK(thrd_create(&t, work, 0) == thrd_success);
    while (!ready)
        CHECK(cnd_timedwait(&event, &m, &until) == thrd_success);
    CHECK(mtx_unlock(&m) == thrd_success);
    CHECK(thrd_join(t, &r) == thrd_success);
    CHECK(r == thrd_success);
    cnd_destroy(&event);
    mtx_destroy(&m);
    return 0;
}
