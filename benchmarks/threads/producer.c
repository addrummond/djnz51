#include <stdint.h>
#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const uint16_t djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

mtx_t mutex;
cnd_t changed;
int16_t data, ready;
volatile uint8_t done;

int produce(void *p) {
    for (int16_t i = 1; i <= 9; ++i) {
        mtx_lock(&mutex);
        while (ready)
            cnd_wait(&changed, &mutex);
        data = i;
        ready = 1;
        cnd_signal(&changed);
        mtx_unlock(&mutex);
    }
    return 1;
}

void main(void) {
    thrd_t t;
    IE = 0x82;
    mtx_init(&mutex, mtx_plain);
    cnd_init(&changed);
    thrd_create(&t, produce, 0);
    int16_t sum = 0;
    for (int16_t i = 0; i < 9; ++i) {
        mtx_lock(&mutex);
        while (!ready)
            cnd_wait(&changed, &mutex);
        sum += data;
        ready = 0;
        cnd_signal(&changed);
        mtx_unlock(&mutex);
    }
    thrd_join(t, 0);
    done = sum;
    __halt();
}
