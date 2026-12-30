#include "check.h"
static int plus(int i) { return i + 1; }
static thread_local int (*fn)(int) = plus;
static thread_local int *links[2];
static thread_local _Bool first = 1;
static thread_local atomic_int index = ATOMIC_VAR_INIT(2);
static int work(void *arg) {
    if (!first || links[0] || links[1] || !fn)
        return 1;
    first = 0;
    links[1] = arg;
    thrd_yield();
    int r = fn(atomic_fetch_add(&index, 1));
    fn = 0;
    return links[1] == arg ? r : 2;
}
static int test(void) {
    for (int i = 0; i < 3; ++i) {
        thrd_t id;
        int r;
        CHECK(thrd_create(&id, work, &i) == thrd_success);
        CHECK(thrd_join(id, &r) == thrd_success);
        CHECK(r == 3);
    }
    CHECK(first && fn && !links[1] && atomic_load(&index) == 2);
    return 0;
}
