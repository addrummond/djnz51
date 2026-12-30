// Inject Timer 0 requests in the simulator. Neither loop yields.
#include <threads.h>
#include <djnz51/threads.h>
#include <stdatomic.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

atomic_uchar token;
volatile unsigned char exchanges, done;

int worker(void *arg) {
    for (int i = 0; i < 10; i++) {
        while (token != 1) {
        }
        ++exchanges;
        token = 0;
    }
    return 42;
}

void main(void) {
    thrd_t t;
    IE = 0x82;
    thrd_create(&t, worker, 0);
    for (int i = 0; i < 10; i++) {
        token = 1;
        while (token) {
        }
    }
    int r;
    thrd_join(t, &r);
    done = r;
    for (;;) {
    }
}
