#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

volatile unsigned ticks;
volatile unsigned char done;
[[djnz51::interrupt(1)]] void tick(void) {
    ++ticks;
    djnz51_scheduler_tick();
}
int worker(void *arg) {
    struct timespec d = {0, 5000000L};
    unsigned start = ticks;
    if (thrd_sleep(&d, 0))
        return 1;
    return ticks - start >= 5 ? 10 : 2;
}
void main(void) {
    IE = 0x82;
    thrd_t t;
    thrd_create(&t, worker, 0);
    int n;
    thrd_join(t, &n);
    done = n;
    for (;;) {
    }
}
