#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;
[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

static mtx_t lock;
static cnd_t space;
static unsigned char item;
volatile unsigned char done;

// Both producers park again before the consumer grants the next turn.
// A fixed scan from slot zero lets the first producer take every turn.
static int producer(void *arg) {
    mtx_lock(&lock);
    for (;;) {
        cnd_wait(&space, &lock);
        item = thrd_current();
    }
}

void main(void) {
    thrd_t a, b;
    IE = 0x82;
    mtx_init(&lock, mtx_plain);
    cnd_init(&space);
    thrd_create(&a, producer, 0);
    thrd_create(&b, producer, 0);
    thrd_yield();
    unsigned char first = 0;
    for (unsigned char i = 0; i < 12; ++i) {
        cnd_signal(&space);
        thrd_yield();
        mtx_lock(&lock);
        if (item == a)
            ++first;
        else if (item != b) {
            done = 99;
            __halt();
        }
        item = 0;
        mtx_unlock(&lock);
    }
    done = 1 + first;
    __halt();
}
