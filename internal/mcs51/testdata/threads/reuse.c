#include <threads.h>
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
thread_local int local = 7;
volatile unsigned char done;
once_flag flag;
int count;
void initialize(void) { count++; }
int worker(void *p) {
    call_once(&flag, initialize);
    int *q = &local;
    ++local;
    thrd_yield();
    return *q;
}
void main(void) {
    thrd_t t;
    IE = 0x82;
    local = 20;
    for (int i = 0; i < 3; i++) {
        thrd_create(&t, worker, 0);
        call_once(&flag, initialize);
        int r;
        thrd_join(t, &r);
        local += r;
    }
    done = local + count;
    for (;;) {
    }
}
