// Inject Timer 0 requests in the simulator. Neither loop yields.
#include <stdint.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const uint16_t djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

_Atomic uint8_t token;
volatile uint8_t exchanges, done;

int worker(void *arg) {
    for (int16_t i = 0; i < 10; i++) {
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
    for (int16_t i = 0; i < 10; i++) {
        token = 1;
        while (token) {
        }
    }
    int r;
    thrd_join(t, &r);
    done = r;
    __halt();
}
