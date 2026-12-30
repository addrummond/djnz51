#ifndef __DJNZ51_SCHEDULER_H
#define __DJNZ51_SCHEDULER_H
#ifndef __DJNZ51_THREADS
#error requires -max-threads
#endif
extern const unsigned djnz51_tick_hz;
extern const unsigned djnz51_quantum;
extern volatile unsigned char __tick_request;
void __advance_tick(void);
#define djnz51_scheduler_tick() (__advance_tick(), (void)(__tick_request = 1))
#endif
