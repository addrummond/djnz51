#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

volatile unsigned char done;
[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
mtx_t m;
cnd_t c;
unsigned char calls;
int timespec_get(struct timespec *now, int base) {
    now->tv_sec = 42;
    now->tv_nsec = ++calls;
    return base;
}
int worker(void *arg) {
    struct timespec end = {42, 3};
    return mtx_timedlock(&m, &end);
}
void main(void) {
    IE = 0x82;
    thrd_t t;
    mtx_init(&m, mtx_timed);
    cnd_init(&c);
    mtx_lock(&m);
    thrd_create(&t, worker, 0);
    int n;
    thrd_join(t, &n);
    struct timespec end = {42, 6};
    if (cnd_timedwait(&c, &m, &end) == thrd_timedout && mtx_unlock(&m) == thrd_success &&
        n == thrd_timedout)
        done = calls;
    for (;;) {
    }
}
