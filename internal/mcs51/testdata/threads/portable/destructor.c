#include "check.h"

static tss_t key;
static int calls;
static void repeat(void *p) {
    if (p == &calls && !tss_get(key))
        ++calls;
    tss_set(key, p);
}
static int work(void *p) {
    if (tss_get(key))
        return 1;
    if (tss_set(key, p) != thrd_success)
        return 2;
    return tss_get(key) == p ? 0 : 3;
}
static int test(void) {
    CHECK(tss_create(&key, repeat) == thrd_success);
    for (int i = 0; i < 3; ++i) {
        thrd_t id;
        int r;
        CHECK(thrd_create(&id, work, &calls) == thrd_success);
        CHECK(thrd_join(id, &r) == thrd_success);
        CHECK(r == 0);
        CHECK(calls == (i + 1) * TSS_DTOR_ITERATIONS);
        CHECK(!tss_get(key));
    }
    tss_delete(key);
    return 0;
}
