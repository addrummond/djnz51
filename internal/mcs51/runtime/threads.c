#include <threads.h>
#include <djnz51/threads.h>
typedef unsigned char byte;
#define N __DJNZ51_THREADS
// The dispatcher recognizes FRESH and RUNNING. Every other slot is
// skipped until a wakeup, join, detach or creation changes its state.
enum { FREE, FRESH, RUNNING, DONE, BLOCKED, SLEEPING };
[[djnz51::data]] volatile byte __current, __state[N], __tick_request;
// The backend emits a switch call for these volatile stores. The exit
// form is also used to park a waiter while the scheduler lock is held.
volatile byte __switch_request, __exit_request;
static byte detached[N], joiner[N];
static unsigned delay[N];
void __thread_destruct(void);
static byte lock_scheduler(void);
static void block_scheduler(void) {
    if (!lock_scheduler())
        for (;;) {
        }
}
static int result[N];
static thrd_start_t entry[N];
static void *arg[N];

static byte lock_scheduler(void) {
    byte enabled;
    __asm__("MOV C, 0xaf\nCLR 0xaf" : "=c"(enabled));
    return enabled;
}
static void unlock_scheduler(byte enabled) {
    if (enabled)
        __asm__("SETB 0xaf");
}

thrd_t thrd_current(void) { return __current; }
int thrd_equal(thrd_t a, thrd_t b) { return a == b; }
void thrd_yield(void) { __switch_request = 1; }

int thrd_create(thrd_t *out, thrd_start_t fn, void *data) {
    const byte enabled = lock_scheduler();
    for (byte i = 1; i < N; ++i) {
        if (__state[i] == FREE) {
            entry[i] = fn;
            arg[i] = data;
            detached[i] = 0;
            *out = i;
            __state[i] = FRESH;
            unlock_scheduler(enabled);
            return thrd_success;
        }
    }
    unlock_scheduler(enabled);
    return thrd_nomem;
}

_Noreturn void thrd_exit(int value) {
    __thread_destruct();
    block_scheduler();
    const byte i = __current;
    result[i] = value;
    if (joiner[i]) {
        __state[joiner[i] - 1] = RUNNING;
        joiner[i] = 0;
    }
    __state[i] = detached[i] ? FREE : DONE;
    // A blocked or sleeping peer is still alive. When all peers have
    // terminated, halt with interrupts masked, as on return from main.
    for (byte j = 0; j < N; ++j)
        if (__state[j] != DONE && __state[j] != FREE)
            __exit_request = 2;
    __halt();
}

int thrd_join(thrd_t i, int *out) {
    if (i >= N || i == __current)
        return thrd_error;
    block_scheduler();
    if (__state[i] == FREE || detached[i] || joiner[i]) {
        unlock_scheduler(1);
        return thrd_error;
    }
    if (__state[i] != DONE) {
        joiner[i] = __current + 1;
        __state[__current] = BLOCKED;
        __exit_request = 1;
        block_scheduler();
    }
    if (out)
        *out = result[i];
    __state[i] = FREE;
    unlock_scheduler(1);
    return thrd_success;
}

int thrd_detach(thrd_t i) {
    if (i >= N)
        return thrd_error;
    const byte enabled = lock_scheduler();
    int r = thrd_error;
    if (__state[i] != FREE && !detached[i] && !joiner[i]) {
        detached[i] = 1;
        if (__state[i] == DONE)
            __state[i] = FREE;
        r = thrd_success;
    }
    unlock_scheduler(enabled);
    return r;
}

void __thread_run(void) {
    const byte i = __current;
    thrd_exit(entry[i](arg[i]));
}

void __advance_tick(void) {
    for (byte i = 0; i < N; ++i)
        if (__state[i] == SLEEPING && --delay[i] == 0)
            __state[i] = RUNNING;
}

static void nap(unsigned ticks) {
    block_scheduler();
    delay[__current] = ticks;
    __state[__current] = SLEEPING;
    __exit_request = 1;
}

int __sleep_ticks(long seconds, long ns) {
    // The first tick can arrive immediately. Count complete intervals
    // after it so a sleep never ends early due to tick phase.
    if (seconds || ns)
        nap(1);
    while (seconds > 0) {
        nap(djnz51_tick_hz);
        --seconds;
    }
    if (ns)
        nap(1 + ((unsigned long long)ns * djnz51_tick_hz - 1) / 1000000000UL);
    return 0;
}

// Measure elapsed calendar time without overflowing signed time_t
// when the deadline would fall beyond its positive range.
int __sleep_utc(long seconds, long ns) {
    struct timespec start, now;
    if (timespec_get(&start, TIME_UTC) != TIME_UTC)
        return -2;
    for (;;) {
        thrd_yield();
        if (timespec_get(&now, TIME_UTC) != TIME_UTC)
            return -2;
        if (now.tv_sec < start.tv_sec)
            continue;
        unsigned long elapsed = (unsigned long)now.tv_sec - (unsigned long)start.tv_sec;
        long fraction = now.tv_nsec - start.tv_nsec;
        if (fraction < 0) {
            if (!elapsed)
                continue;
            --elapsed;
            fraction += 1000000000L;
        }
        if (elapsed > (unsigned long)seconds ||
            (elapsed == (unsigned long)seconds && fraction >= ns))
            return 0;
    }
}
int thrd_sleep(const struct timespec *d, struct timespec *left) {
    const long seconds = d->tv_sec, ns = d->tv_nsec;
    if (seconds < 0 || ns < 0 || ns >= 1000000000L)
        return -2;
    if (!seconds && !ns)
        return 0;
    return __sleep_ticks(seconds, ns);
}

int mtx_init(mtx_t *m, int kind) {
    if (kind < 0 || kind > 3)
        return thrd_error;
    m->kind = kind;
    m->waiters = 0;
    m->depth = 0;
    return thrd_success;
}
void mtx_destroy(mtx_t *m) {}
static int trylock_locked(mtx_t *m) {
    int r = thrd_busy;
    if (!m->depth) {
        m->owner = __current;
        m->depth = 1;
        r = thrd_success;
    } else if ((m->kind & mtx_recursive) && m->owner == __current) {
        if (m->depth == 255)
            r = thrd_error;
        else {
            ++m->depth;
            r = thrd_success;
        }
    }
    return r;
}
int mtx_trylock(mtx_t *m) {
    const byte enabled = lock_scheduler();
    const int r = trylock_locked(m);
    unlock_scheduler(enabled);
    return r;
}
// Each slot waits on at most one condition or mutex. Register the
// waiter and release the CPU in one masked transition.
static void *waiting[N];
static byte notify_locked(void *object, byte all, byte start);
int mtx_lock(mtx_t *m) {
    for (;;) {
        block_scheduler();
        const int r = trylock_locked(m);
        if (r != thrd_busy) {
            unlock_scheduler(1);
            return r;
        }
        ++m->waiters;
        waiting[__current] = m;
        __state[__current] = BLOCKED;
        __exit_request = 1;
    }
}
static void release_mutex(mtx_t *m) {
    if (--m->depth == 0 && m->waiters) {
        --m->waiters;
        // The low two bits hold the mutex kind. The upper bits
        // remember where to start the next search for a waiter.
#if N > 2
        byte next = notify_locked(m, 0, m->kind >> 2);
        m->kind = (m->kind & 3) | (next << 2);
#else
        notify_locked(m, 0, 0);
#endif
    }
}
int mtx_unlock(mtx_t *m) {
    const byte enabled = lock_scheduler();
    int r = thrd_error;
    if (m->depth && m->owner == __current) {
        release_mutex(m);
        r = thrd_success;
    }
    unlock_scheduler(enabled);
    return r;
}
static int expired(const struct timespec *until) {
    struct timespec now;
    if (timespec_get(&now, TIME_UTC) != TIME_UTC)
        return thrd_error;
    if (now.tv_sec > until->tv_sec ||
        (now.tv_sec == until->tv_sec && now.tv_nsec >= until->tv_nsec))
        return thrd_timedout;
    return thrd_success;
}
int mtx_timedlock(mtx_t *m, const struct timespec *until) {
    int r = mtx_trylock(m);
    if (r != thrd_busy)
        return r;
    r = expired(until);
    if (r)
        return r;
    do {
        thrd_yield();
        r = expired(until);
        if (r)
            return r;
        r = mtx_trylock(m);
    } while (r == thrd_busy);
    return r;
}

int cnd_init(cnd_t *c) {
    *c = 0;
    return thrd_success;
}
void cnd_destroy(cnd_t *c) {}
static byte notify_locked(void *c, byte all, byte start) {
#if N == 2
    // Only the other slot can be waiting.
    byte i = __current ^ 1;
    if (waiting[i] == c) {
        waiting[i] = 0;
        __state[i] = RUNNING;
    }
#else
    byte i = start;
    do {
        if (waiting[i] == c) {
            waiting[i] = 0;
            __state[i] = RUNNING;
            if (!all)
                return i + 1 == N ? 0 : i + 1;
        }
        if (++i == N)
            i = 0;
    } while (i != start);
#endif
    return start;
}
static int notify(cnd_t *c, byte all) {
    const byte enabled = lock_scheduler();
#if N > 2
    *c = notify_locked(c, all, *c);
#else
    notify_locked(c, all, 0);
#endif
    unlock_scheduler(enabled);
    return thrd_success;
}
int cnd_signal(cnd_t *c) { return notify(c, 0); }
int cnd_broadcast(cnd_t *c) { return notify(c, 1); }
static int wait_begin(cnd_t *c, mtx_t *m) {
    block_scheduler();
    if (m->owner != __current || m->depth != 1) {
        unlock_scheduler(1);
        return thrd_error;
    }
    waiting[__current] = c;
    release_mutex(m);
    return thrd_success;
}
int cnd_wait(cnd_t *c, mtx_t *m) {
    if (wait_begin(c, m))
        return thrd_error;
    __state[__current] = BLOCKED;
    __exit_request = 1;
    return mtx_lock(m);
}
int cnd_timedwait(cnd_t *c, mtx_t *m, const struct timespec *until) {
    if (wait_begin(c, m))
        return thrd_error;
    unlock_scheduler(1);
    int r = 0;
    for (;;) {
        r = expired(until);
        block_scheduler();
        if (!waiting[__current]) {
            r = 0;
            break;
        }
        if (r) {
            waiting[__current] = 0;
            break;
        }
        unlock_scheduler(1);
        thrd_yield();
    }
    unlock_scheduler(1);
    if (mtx_lock(m))
        return thrd_error;
    return r;
}

void call_once(once_flag *flag, void (*fn)(void)) {
    for (;;) {
        byte enabled = lock_scheduler();
        const byte state = *flag;
        if (!state)
            *flag = 1;
        unlock_scheduler(enabled);
        if (state == 2)
            return;
        if (!state) {
            fn();
            enabled = lock_scheduler();
            *flag = 2;
            unlock_scheduler(enabled);
            return;
        }
        thrd_yield();
    }
}

#define KEYS 2
static byte used[KEYS];
static tss_dtor_t cleanup[KEYS];
static void *values[KEYS * N];
int tss_create(tss_t *out, tss_dtor_t fn) {
    const byte enabled = lock_scheduler();
    for (byte i = 0; i < KEYS; ++i) {
        if (!used[i]) {
            used[i] = 1;
            cleanup[i] = fn;
            for (byte j = 0; j < N; ++j)
                values[i * N + j] = 0;
            *out = i;
            unlock_scheduler(enabled);
            return thrd_success;
        }
    }
    unlock_scheduler(enabled);
    return thrd_error;
}
void tss_delete(tss_t key) {
    const byte enabled = lock_scheduler();
    used[key] = 0;
    unlock_scheduler(enabled);
}
int tss_set(tss_t key, void *v) {
    values[key * N + __current] = v;
    return thrd_success;
}
void *tss_get(tss_t key) { return values[key * N + __current]; }
void __thread_destruct(void) {
    for (byte pass = 0; pass < TSS_DTOR_ITERATIONS; ++pass) {
        byte again = 0;
        for (byte i = 0; i < KEYS; ++i) {
            const byte enabled = lock_scheduler();
            void *const p = values[i * N + __current];
            const tss_dtor_t fn = cleanup[i];
            values[i * N + __current] = 0;
            if (used[i] && p && fn) {
                unlock_scheduler(enabled);
                fn(p);
                again = 1;
            } else
                unlock_scheduler(enabled);
        }
        if (!again)
            return;
    }
    // The last callback can set any key again. A reused slot must
    // start with null values even when the pass limit is exhausted.
    for (byte i = 0; i < KEYS; ++i) {
        values[i * N + __current] = 0;
    }
}

// Each worker needs a distinct entry symbol for its initial stack frame.
// Slot zero starts in main.
#define WORKER(i) void __thread##i(void) { __thread_run(); for (;;) {} }
WORKER(1)
#if N > 2
WORKER(2)
#endif
#if N > 3
WORKER(3)
#endif
#if N > 4
WORKER(4)
#endif
#if N > 5
WORKER(5)
#endif
#if N > 6
WORKER(6)
#endif
#if N > 7
WORKER(7)
#endif
#if N > 8
WORKER(8)
#endif
#if N > 9
WORKER(9)
#endif
#if N > 10
WORKER(10)
#endif
#if N > 11
WORKER(11)
#endif
#if N > 12
WORKER(12)
#endif
#if N > 13
WORKER(13)
#endif
#if N > 14
WORKER(14)
#endif
#if N > 15
WORKER(15)
#endif
