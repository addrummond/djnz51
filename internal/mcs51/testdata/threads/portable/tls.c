#include "check.h"

static int shared = 6;
struct pair {
    int x;
    unsigned char y;
};
static thread_local struct pair pair = {10, 20};
static thread_local int array[] = {1, 2, 3};
static thread_local int *ptr = &shared;
static thread_local const unsigned char bytes[] = {4, 5};
static thread_local volatile int count;
static thread_local union data {
    unsigned int word;
    unsigned char low;
} data = {7};
static int change(void) {
    static thread_local int local[2] = {8, 9};
    int r = pair.x + pair.y + array[1] + *ptr + bytes[1] + count + data.word + local[1];
    pair.x = 0;
    pair.y = 0;
    ptr = &array[0];
    ++array[1];
    ++count;
    ++data.low;
    ++local[1];
    thrd_yield();
    return r;
}
static int work(void *p) { return change(); }
static int test(void) {
    CHECK(change() == 59);
    for (int i = 0; i < 2; ++i) {
        thrd_t id;
        int r;
        CHECK(thrd_create(&id, work, 0) == thrd_success);
        CHECK(thrd_join(id, &r) == thrd_success);
        CHECK(r == 59);
    }
    CHECK(change() == 28);
    return 0;
}
