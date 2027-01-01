#include <stdint.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const uint16_t djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

volatile uint8_t done;
volatile uint8_t hits[2];

static int16_t play(void) {
    thrd_t id = thrd_current();
    for (uint8_t i = 0; i < 32; ++i) {
        ++hits[id];
        thrd_yield();
    }
    return hits[id];
}

int worker(void *p) { return play(); }

void main(void) {
    thrd_t t;
    int result;
    IE = 0x82;
    thrd_create(&t, worker, 0);
    int16_t total = play();
    thrd_join(t, &result);
    done = total + result;
    __halt();
}
