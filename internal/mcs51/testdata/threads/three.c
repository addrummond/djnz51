#include <threads.h>
#include <stdatomic.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;
[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
volatile unsigned char done;
static atomic_uchar first, second;

static int worker(void *p) {
    unsigned char id = thrd_current();
    unsigned char value = 0;
    for (unsigned char i = 0; i < 14; ++i) {
        thrd_yield();
        value += id;
    }
    if (id == 1)
        first = value;
    else
        second = value;
    return 0;
}

void main(void) {
    thrd_t a, b;
    IE = 0x82;
    thrd_create(&a, worker, 0);
    thrd_create(&b, worker, 0);
    while (first != 14 || second != 28)
        thrd_yield();
    done = first + second;
    __halt();
}
