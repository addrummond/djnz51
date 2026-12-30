#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }

mtx_t mutex;
cnd_t changed;
int data, ready;
volatile unsigned char done;

int produce(void *p) {
    for (int i = 1; i <= 9; ++i) {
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
    int sum = 0;
    for (int i = 0; i < 9; ++i) {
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
    for (;;) {
    }
}
