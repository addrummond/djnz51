#include "check.h"
static tss_t key, other;
static int calls;
static void bad(void *p) { ++calls; }
static int work(void *arg) {
    if (tss_get(other) || tss_get(key))
        return 1;
    if (tss_set(key, arg) != thrd_success)
        return 2;
    tss_delete(key);
    if (tss_set(other, arg) != thrd_success)
        return 3;
    return tss_get(other) == arg ? 0 : 4;
}
static int test(void) {
    thrd_t id;
    int r;
    CHECK(tss_create(&key, bad) == thrd_success);
    CHECK(tss_create(&other, 0) == thrd_success);
    CHECK(tss_set(other, &r) == thrd_success);
    CHECK(thrd_create(&id, work, &calls) == thrd_success);
    CHECK(thrd_join(id, &r) == thrd_success);
    CHECK(!r && !calls && tss_get(other) == &r);
    tss_delete(other);
    return 0;
}
