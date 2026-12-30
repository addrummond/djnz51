#include "check.h"

static mtx_t m;
static atomic_int ready;
static int shared;
static int work(void *arg) {
    int busy = mtx_trylock(&m);
    atomic_store(&ready, 1);
    if (busy != thrd_busy)
        return 1;
    if (mtx_lock(&m) != thrd_success)
        return 2;
    shared += 7;
    return mtx_unlock(&m) == thrd_success ? 0 : 3;
}
static int test(void) {
    thrd_t id;
    int r;
    CHECK(mtx_init(&m, mtx_recursive | mtx_timed) == thrd_success);
    CHECK(mtx_lock(&m) == thrd_success);
    CHECK(mtx_trylock(&m) == thrd_success);
    CHECK(thrd_create(&id, work, 0) == thrd_success);
    while (!atomic_load(&ready))
        thrd_yield();
    CHECK(mtx_unlock(&m) == thrd_success);
    thrd_yield();
    shared = 35;
    CHECK(mtx_unlock(&m) == thrd_success);
    CHECK(thrd_join(id, &r) == thrd_success);
    CHECK(!r && shared == 42);
    mtx_destroy(&m);
    return 0;
}
