#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;
[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

static mtx_t lock;
volatile unsigned char done;

static int worker(void *arg) {
    mtx_lock(&lock);
    unsigned char id = thrd_current();
    mtx_unlock(&lock);
    done = id;
    return 0;
}

void main(void) {
    thrd_t a, b;
    IE = 0x82;
    mtx_init(&lock, mtx_recursive);
    mtx_lock(&lock);
    thrd_create(&a, worker, 0);
    thrd_create(&b, worker, 0);
    thrd_yield();

    // Reacquire before the first waiter runs. It must queue again.
    // The second unlock must wake the other waiter.
    mtx_unlock(&lock);
    mtx_lock(&lock);
    thrd_yield();
    mtx_lock(&lock);
    mtx_unlock(&lock);
    mtx_unlock(&lock);
    thrd_yield();
    __halt();
}
