#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
tss_t key;
int count;
volatile unsigned char done;
void destroy(void *p) {
    if (p == &count && !tss_get(key))
        ++count;
    tss_set(key, p);
}
int worker(void *arg) {
    if (tss_get(key))
        return -1;
    tss_set(key, arg);
    return 10;
}
void main(void) {
    IE = 0x82;
    thrd_t t;
    tss_create(&key, destroy);
    thrd_create(&t, worker, &count);
    int n;
    thrd_join(t, &n);
    tss_delete(key);
    done = count + n;
    for (;;) {
    }
}
