#include <efm8lb1.h>
#include <threads.h>
#include <djnz51/threads.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
mtx_t m;
volatile unsigned char done, stage;
static int shared;
int worker(void *arg) {
    if (mtx_trylock(&m) != thrd_busy)
        return -1;
    stage = 1;
    mtx_lock(&m);
    shared += 10;
    mtx_unlock(&m);
    return 2;
}
void main(void) {
    thrd_t id;
    int n;
    IE = 0x82;
    mtx_init(&m, mtx_recursive);
    mtx_lock(&m);
    mtx_lock(&m);
    thrd_create(&id, worker, 0);
    while (!stage)
        thrd_yield();
    mtx_unlock(&m);
    thrd_yield();
    shared = 30;
    mtx_unlock(&m);
    thrd_join(id, &n);
    done = shared + n;
    for (;;) {
    }
}
