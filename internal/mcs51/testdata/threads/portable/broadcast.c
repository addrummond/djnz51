#include "check.h"
static mtx_t m;
static cnd_t event;
static int ready, value;
static int work(void *arg) {
    mtx_lock(&m);
    ++ready;
    while (!value)
        cnd_wait(&event, &m);
    int r = value;
    mtx_unlock(&m);
    return r;
}
static int test(void) {
    thrd_t a, b;
    int x, y;
    CHECK(mtx_init(&m, mtx_plain) == thrd_success);
    CHECK(cnd_init(&event) == thrd_success);
    CHECK(cnd_signal(&event) == thrd_success);
    CHECK(thrd_create(&a, work, 0) == thrd_success);
    CHECK(thrd_create(&b, work, 0) == thrd_success);
    for (;;) {
        mtx_lock(&m);
        if (ready == 2)
            break;
        mtx_unlock(&m);
        thrd_yield();
    }
    value = 21;
    CHECK(cnd_broadcast(&event) == thrd_success);
    CHECK(mtx_unlock(&m) == thrd_success);
    CHECK(thrd_join(a, &x) == thrd_success);
    CHECK(thrd_join(b, &y) == thrd_success);
    CHECK(x == 21 && y == 21);
    mtx_destroy(&m);
    cnd_destroy(&event);
    return 0;
}
