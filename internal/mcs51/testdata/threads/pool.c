#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
volatile unsigned char done, count;
int first(void *p) {
    thrd_yield();
    return thrd_current();
}
int second(void *p) {
    ++count;
    return 20 + thrd_current();
}
void main(void) {
    thrd_t a, b, c;
    IE = 0x82;
    if (thrd_create(&a, first, 0) || thrd_create(&b, second, 0))
        for (;;) {
        }
    if (thrd_equal(a, b) || thrd_create(&c, first, 0) != thrd_nomem)
        for (;;) {
        }
    if (thrd_detach(b))
        for (;;) {
        }
    int r, s;
    thrd_join(a, &r);
    while (!count)
        thrd_yield();
    thrd_create(&c, second, 0);
    thrd_join(c, &s);
    done = r + s + count;
    for (;;) {
    }
}
