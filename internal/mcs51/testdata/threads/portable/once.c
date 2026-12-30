#include "check.h"

static once_flag flag = ONCE_FLAG_INIT;
static int value, calls;
static void init(void) {
    ++calls;
    thrd_yield();
    value = 81;
}
static int work(void *arg) {
    call_once(&flag, init);
    return value;
}
static int test(void) {
    thrd_t id;
    int r;
    CHECK(thrd_create(&id, work, 0) == thrd_success);
    CHECK(work(0) == 81);
    CHECK(thrd_join(id, &r) == thrd_success);
    CHECK(r == 81 && calls == 1);
    return 0;
}
