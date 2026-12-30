#include "check.h"
static atomic_int ready;
static int value;
static int work(void *arg) {
    while (!atomic_load_explicit(&ready, memory_order_acquire))
        thrd_yield();
    value += 2;
    atomic_store_explicit(&ready, 2, memory_order_release);
    return 0;
}
static int test(void) {
    thrd_t id;
    CHECK(thrd_create(&id, work, 0) == thrd_success);
    CHECK(thrd_detach(id) == thrd_success);
    value = 40;
    atomic_store_explicit(&ready, 1, memory_order_release);
    while (atomic_load_explicit(&ready, memory_order_acquire) != 2)
        thrd_yield();
    CHECK(value == 42);
    return 0;
}
