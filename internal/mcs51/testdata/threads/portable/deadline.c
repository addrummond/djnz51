#include "check.h"
#ifdef __DJNZ51__
int timespec_get(struct timespec *now, int base) {
    now->tv_sec = 7;
    now->tv_nsec = 0;
    return base;
}
#endif
static mtx_t m;
static cnd_t c;
static struct timespec until = {1, 0};
static int work(void *p) { return mtx_timedlock(&m, &until); }
static int test(void) {
    thrd_t id;
    int r;
    CHECK(mtx_init(&m, mtx_timed) == thrd_success);
    CHECK(cnd_init(&c) == thrd_success);
    CHECK(mtx_lock(&m) == thrd_success);
    CHECK(thrd_create(&id, work, 0) == thrd_success);
    CHECK(thrd_join(id, &r) == thrd_success);
    CHECK(r == thrd_timedout);
    CHECK(cnd_timedwait(&c, &m, &until) == thrd_timedout);
    CHECK(mtx_unlock(&m) == thrd_success);
    cnd_destroy(&c);
    mtx_destroy(&m);
    return 0;
}
