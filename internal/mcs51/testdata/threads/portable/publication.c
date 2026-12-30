#include "check.h"

static thrd_t id;
static int shared;
static int work(void *arg) {
    if (!thrd_equal(id, thrd_current()) || *(int *)arg != 1234)
        return -1;
    shared += 17;
    thrd_exit(27);
    return -2;
}
static int test(void) {
    int local = 1234;
    for (int i = 0; i < 8; ++i) {
        int r;
        shared = i;
        CHECK(thrd_create(&id, work, &local) == thrd_success);
        CHECK(!thrd_equal(thrd_current(), id));
        CHECK(thrd_join(id, &r) == thrd_success);
        CHECK(r == 27 && shared == i + 17);
    }
    return 0;
}
