#include <threads.h>
#include <stdint.h>
#include <stdatomic.h>
#include <stddef.h>
#ifdef __STDC_NO_THREADS__
#error threads are required
#endif

static int test(void);
#define CHECK(x)                                                                         \
    do {                                                                                 \
        if (!(x))                                                                        \
            return __LINE__;                                                             \
    } while (0)
#ifdef __DJNZ51__
#include <djnz51/threads.h>
#include <efm8lb1.h>

const unsigned djnz51_tick_hz = 1000;

[[djnz51::interrupt(1)]] void tick(void) { djnz51_scheduler_tick(); }
[[djnz51::data]] volatile unsigned char done;
void main(void) {
    IE = 0x82;
    int failure = test();
    done = failure ? 128 | failure : 42;
    for (;;) {
    }
}
#else
int main(void) { return test(); }
#endif
