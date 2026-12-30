#ifndef __DJNZ51_THREADS_H
#define __DJNZ51_THREADS_H
#ifndef __DJNZ51_THREADS
#error requires -max-threads
#endif
#include <time.h>
typedef unsigned char thrd_t;
typedef int (*thrd_start_t)(void *);
enum { thrd_success, thrd_error, thrd_nomem, thrd_busy, thrd_timedout };
int thrd_create(thrd_t *, thrd_start_t, void *);
_Noreturn void thrd_exit(int);
int thrd_join(thrd_t, int *);
int thrd_detach(thrd_t);
thrd_t thrd_current(void);
int thrd_equal(thrd_t, thrd_t);
void thrd_yield(void);
int thrd_sleep(const struct timespec *, struct timespec *);

enum { mtx_plain = 0, mtx_recursive = 1, mtx_timed = 2 };
typedef struct {
    unsigned char owner, depth, kind, waiters;
} mtx_t;
typedef unsigned char cnd_t;
typedef unsigned char once_flag;
#define ONCE_FLAG_INIT 0
int mtx_init(mtx_t *, int);
void mtx_destroy(mtx_t *);
int mtx_lock(mtx_t *);
int mtx_trylock(mtx_t *);
int mtx_timedlock(mtx_t *, const struct timespec *);
int mtx_unlock(mtx_t *);
int cnd_init(cnd_t *);
void cnd_destroy(cnd_t *);
int cnd_signal(cnd_t *);
int cnd_broadcast(cnd_t *);
int cnd_wait(cnd_t *, mtx_t *);
int cnd_timedwait(cnd_t *, mtx_t *, const struct timespec *);
void call_once(once_flag *, void (*)(void));

#define TSS_DTOR_ITERATIONS 4
typedef unsigned char tss_t;
typedef void (*tss_dtor_t)(void *);
int tss_create(tss_t *, tss_dtor_t);
void tss_delete(tss_t);
int tss_set(tss_t, void *);
void *tss_get(tss_t);
#define thread_local _Thread_local
#endif
