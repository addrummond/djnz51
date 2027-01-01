# Preemptive threads on the 8051

Use [the digits example](#computing-e-and-π-on-two-threads) to see
output in a browser. For a smaller first test, the [SB1 example](../benchmarks/threads/sb1.c)
exchanges a token between `main` and one worker using Timer 2. Neither
thread yields. The result stays in RAM.

## Choose a slot count

Count `main` and the maximum number of workers that can hold slots at
once. Include workers that have returned but haven't been joined or
detached. For one worker, start with two slots.

```sh
djnz51 -target efm8sb10f8g -max-threads 2 \
  -html -o threads.hex benchmarks/threads/sb1.c
```

Open `threads.hex.html`, select **Simulator** and click **Run**.
When the simulator pauses at `__halt()`, inspect `done` and `exchanges`
under **Go to symbol**. Expect hex `2A` (the returned value 42) and
`20` (32 exchanges). With two slots the example switches every tick.
Try `-max-threads 3` for a spare slot and a five-tick slice.

If the pool is full, `thrd_create` returns `thrd_nomem`. Check the result
before using the handle. A larger pool reserves more RAM even when slots
are idle. The compiler keeps stacks in internal RAM when all slots fit.
Otherwise it swaps suspended stacks to XDATA. Check the [memory map](#reading-the-map) after resizing it.

Use `-max-threads N` for 2 to 16 slots, subject to available DATA,
stack, XDATA and flash. Zero disables threading by default.
Threaded builds define `__DJNZ51_THREADS` with the slot count.
Ordinary builds define `__STDC_NO_THREADS__` and have no scheduler,
worker frames, timer setup or stack images.

## Setting the tick rate and time slice

Include `<djnz51/threads.h>` and define the settings at file scope in
one C file. The header declares them for use in other files.

```c
#include <stdint.h>
#include <djnz51/threads.h>

const uint16_t djnz51_tick_hz = 1000;
const uint16_t djnz51_quantum = 5;
```

* Define `djnz51_tick_hz` to match the timer interrupt rate in Hz
  (1 to 32767). The tick-based implementation of `thrd_sleep` uses it
  to convert durations into ticks. Firmware still configures the timer.
* Define `djnz51_quantum` for 1 to 255 ticks per round-robin slice.
  If you omit the definition, the scheduler uses one tick. Blocking or
  yielding can end the slice early.

At 1000 Hz, five ticks give each runnable thread a nominal 5 ms turn.
The compiler resolves the settings across source files and reports them
in the HTML memory map. Startup needs no scheduler initialization call.

Use `djnz51_tick_hz` directly in timer setup code. If an expression
must be an integer constant expression in C, as in `_Static_assert`,
use an enum for the shared value, as [sb1.c](../benchmarks/threads/sb1.c)
does for its timer period and tick rate.

## Computing e and π on two threads

[digits.c](../benchmarks/threads/digits.c) runs two calculations on an
8 KB EFM8SB1. Main calls `calculate_e()` and the worker calls
`calculate_pi()`. Both use the same decimal division routine. Neither calls
`thrd_yield`. Timer 2 requests a switch every 200 µs, even in the middle
of a floating-point division.

The [SLSTK2022A build](development/threads.md#busy-bee-hardware-probes)
runs at 49 MHz. Both targets use `float24_t` arithmetic.

From the repository root, build the SB1 example and its HTML memory map.
Keep the [threads](../benchmarks/threads) and [serial](../benchmarks/serial)
directories together. The source includes the matching clock headers.
For the BB3 simulator, substitute `-target efm8bb31f64g`. Both builds
use the [bundled timer and UART0 models](simulator.md#peripheral-plugins).

```sh
djnz51 -target efm8sb10f8g -max-threads 2 \
  -html -o digits.hex benchmarks/threads/digits.c
```

To try it without hardware, open `digits.hex.html`, select **Simulator**
and click **Run**. The [console](simulator.md#firmware-console) opens on
the first output byte. Both calculations run under Timer 2 preemption
and print one more decimal place per line. Adding
`-semihosting` to the build above selects the other output path. For
either build, try the following from the command line.

```sh
djnz51 sim -console -steps 10000000 digits.hex
```

**Check the wiring before flashing.** UART0 drives P0.4 as a push-pull
output. Use a board where this is safe, with a compatible serial receiver
on that pin and a common ground. The BB3 build also drives P2.2 to enable
the starter kit's virtual serial port. The firmware only transmits. Follow the
[programming and console guide](hardware.md) for your adapter and open
the console at 115200 baud, 8N1.

For [C2 output](hardware.md#semihosted-stdout) without UART setup or
application pin I/O, use the same source with `-semihosting`. The final
command replaces the application on an SB1 via the default USB adapter.
[Check the target and dry run](hardware.md#before-writing-flash) first.

```sh
djnz51 -target efm8sb10f8g -max-threads 2 \
  -semihosting -o digits-c2.hex benchmarks/threads/digits.c
djnz51 c2 flash -target efm8sb10f8g -dry-run digits-c2.hex
djnz51 c2 flash -semihosting digits-c2.hex
```

The default buffer fits a complete line. The newline stops the CPU
while the debugger copies the line. Timer 2 can still preempt a writer
while it fills the shared buffer, so both builds hold the same lock.

The SB1 UART simulator prints the following.

```text
e  2.7
e  2.71
pi 3.1
e  2.718
pi 3.14
e  2.7182
pi 3.141
e  2.71828
pi 3.1415
e  2.718281
pi 3.14159
e  2.7182818
pi 3.141592
e  2.71828182
pi 3.1415926
e  2.718281828
pi 3.14159265
e  2.7182818284
pi 3.141592653
e  2.71828182845
pi 3.1415926535
e  2.718281828459
pi 3.14159265358
pi 3.141592653589
Done.
```

Each thread stops after twelve decimal places. To choose a shorter run,
set `max_places` in `digits.c` to a value from 1 to 11 and rebuild.
The last writer prints `Done.` after both final results. Main calls
`thrd_exit(0)` after computing e, and the π worker returns. The last
thread to exit calls `__halt()` with interrupts masked. The simulator
shows **Program finished**. Select **Reset** to run both calculations again.

### How it works

* **Incremental decimal arithmetic.** Each thread keeps its current term
  and running sum in two `_Thread_local` arrays. Each holds an integer
  digit, twelve fractional places and four guard digits. Starting at 1,
  the e thread divides its term by successive integers starting at 1.
  Starting at 2, the π thread multiplies its term by `i / (2i + 1)`
  for i = 1, 2, … . Both add each new term to the sum. For p decimal
  places, e runs through step p + 6 and π through step 4p + 1.
  The formatter truncates the sum for display, preserving the remaining
  digits for the next step.
* **Preemption during arithmetic.** Both threads use
  [`float24_t`](floating-point.md) to bring down a digit, divide and
  compute the remainder. Timer 2 can interrupt all four arithmetic
  operations in either thread. All whole-number intermediates fit exactly.
* **Serial output with `<stdio.h>`.** The example binds `uart_tx` with
  `[[djnz51::putchar]]`. It writes a byte to UART0 and waits for the transmit
  flag. Each thread calls `printf` once per line. The compiler can follow
  the constant format string at compile time while leaving the digits and
  UART writes to the running program.
* **One console, two writers.** Each thread calls `mtx_lock` before
  `printf` and `mtx_unlock` after the newline. If the other thread is
  printing, the caller blocks until it can take the mutex. This keeps
  each line intact even if Timer 2 interrupts a writer.
* **Coordinating progress.** The console mutex also protects the number
  of places each thread has printed. If the next line would put a thread
  more than two places ahead, `cnd_wait` releases the mutex while it waits.
  Each writer calls `cnd_signal` after updating its count. The waiting
  thread reacquires the mutex and checks the counts again.
* **One saved stack in XDATA.** Open `digits.hex.html` and inspect the scheduler
  slots. The running thread uses the hardware stack in internal RAM.
  The suspended thread keeps its stack and arithmetic temporaries in
  XDATA. On a switch the two threads exchange their state in place.

To check a raw capture, see [verifying the serial output](development/threads.md#floating-point-preemption-and-serial-output).

## Supplying the tick

Include `<threads.h>` for the C11 thread API. In the file that defines
the timer interrupt handler, explicitly include `<djnz51/threads.h>` for
`djnz51_scheduler_tick()`.

Firmware configures the timer, acknowledges its interrupt and owns
interrupt enables and priorities. Use a [source interrupt](interrupts.md)
at priority zero. Call the intrinsic directly at one site in that handler.
The switch takes place after the handler body returns.

```c
#include <efm8sb1.h>
#include <djnz51/threads.h>

[[djnz51::interrupt(TIMER2_VECTOR)]] void tick(void) {
    TMR2CN0_TF2H = 0;
    djnz51_scheduler_tick();
}
```

If switching time matters, add `[[djnz51::hot]] void tick(void);` before
the interrupt definition above. Put the hint on a separate declaration
because the definition already carries the interrupt attribute. At hot
level 2 or higher the compiler can spend flash on larger copy loops for
both preemption and voluntary yields. It retries with compact loops if
the image exceeds flash. Use `-speed=0` to compare
[simulated timings](development/threads.md#timing-probes) without hints.

Startup initializes main and the slot pool before entering main. Create
workers before enabling interrupts if they must wait for initialization.
Keep the timer source and global interrupts enabled during yields and
blocking calls. The compiler diagnoses straight-line literal disables.
The runtime traps on disabled EA during a switch and checks the IE source
bit for vectors 0 through 5. It cannot detect a stopped timer or verify
all peripheral masks. Keep thread operations in thread code. Use atomics
to communicate with interrupt handlers.

Check the timer input clock and prescaler. The SB1 example uses the
nominal 2.5 MHz reset clock and 2,500 clocks per auto-reload period.
The [EFM8SB1 reference manual](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf)
describes oscillator accuracy and timer modes. A delayed handler leaves
the reload phase intact. Several overflows can set the same pending flag
and count as just one delivered tick. Sleep and slice durations can
therefore stretch. Leave enough time between ticks for the longest
switch, interrupt traffic and useful application work.

## Using the library

Include `<threads.h>`. Check return codes, particularly `thrd_nomem`
when all worker slots are occupied.

* `thrd_create` takes an `int (*)(void *)` and an argument. The argument
  and anything it points to must remain valid until the worker finishes
  using them. A worker return passes its result to `thrd_exit`.
* `thrd_join` waits for one worker, optionally collects the result and
  releases the slot. `thrd_detach` releases it on exit or immediately if
  already finished. A slot can be reused. Discard stale handles. Use
  `thrd_current` and `thrd_equal` for live thread identities. Slot zero
  belongs to main. Returning from main halts the firmware with interrupts
  masked. Call `thrd_exit` from main to let other threads finish. The last
  thread runs its key destructors and halts, even with unjoined results.
  The freestanding target has no host process or exit status service.
* `thrd_yield` offers the next runnable slot a turn. `thrd_sleep` accepts
  a nonnegative relative `struct timespec`. When firmware defines
  `timespec_get`, sleep yields until that clock has advanced by the
  requested duration. A backward adjustment can extend the wait. Without
  a calendar clock, sleep counts delivered ticks, rounds up and allows
  for the partial first interval. Keep that tick rate steady. Invalid
  durations and clock failures return −2. There is no signal delivery
  service, so sleep leaves the remaining-time argument untouched.
  When all threads are blocked the dispatcher scans with interrupts enabled.
* `mtx_init`, `mtx_lock`, `mtx_trylock`, `mtx_timedlock`, `mtx_unlock` and
  `mtx_destroy` support plain, timed and recursive mutexes. Recursive
  depth is limited to 255. Use `cnd_init`, `cnd_wait`, `cnd_timedwait`,
  `cnd_signal`, `cnd_broadcast` and `cnd_destroy` with a mutex held once
  on entry to a wait. Recheck the predicate after reacquiring it.
  Single wakeups rotate through the waiting slots separately for each
  mutex and condition. This does not guarantee FIFO ordering or transfer
  ownership. Another thread can acquire a mutex before a woken waiter runs.
* For absolute timed waits implement
  `int timespec_get(struct timespec *now, int base)` in firmware. Return
  `TIME_UTC` for a coherent calendar reading or zero on failure. The
  runtime yields between attempts and checks this clock again. Clock
  failure returns `thrd_error`. The minimal `<time.h>` uses signed
  32-bit seconds and nanoseconds.
* `call_once` takes a shared `once_flag` initialized to `ONCE_FLAG_INIT`.
  Protect ordinary shared state with synchronization or use
  [C11 atomics](interrupts.md#atomics). Volatile alone cannot make a
  multi-byte update indivisible.
* Threads can share a single [lookup table in CODE](compiler.md#placement).
  Even without `const`, an initialized array can qualify if all threads
  only read it by index and its address never escapes.
* Use `_Thread_local` or `thread_local` consistently on all declarations
  of the same object. At block scope also specify `static` or `extern`.
  Scalars, pointers, arrays, structs and unions use separate RAM per
  slot, including const objects. Each fresh worker starts with the
  declared initializer and any implicit zero bytes. A pointer initializer
  may refer to shared static storage. Static address initializers cannot
  refer to a thread-local object. Keep TLS accesses out of handlers.
* `tss_create`, `tss_set`, `tss_get` and `tss_delete` provide two keys
  for per-thread pointer values. Exit clears each value before invoking
  its destructor and makes up to four passes. Values remaining after
  the last pass are discarded before the slot can be reused.

## Reading the map

Each slot has private parameters, automatic variables, temporaries,
recursive saves and callback specializations. Overlays reuse storage
within that slot. Static objects stay shared. Pointers to live local
objects keep their addresses while the owner is suspended.

The JSON map's
`Scheduler.Slots` and the HTML memory map show each slot's call path,
frame range and XDATA image.
`Scheduler.SharedBytes` gives the number of direct RAM bytes copied
to each slot's XDATA image on a switch. The compiler can use this space
to share compiled functions or, when private frames would overflow
direct RAM, to run separate call graphs in the same RAM. Larger copies
take longer, so check that the tick period leaves time for useful work.
The field is absent when no extra bytes are needed.

With two slots, the dispatcher exchanges the active and suspended
threads in place. Both slots show the same XDATA address in the map
and `Scheduler.Exchange` is true. The buffer fits the larger image.
With three or more slots each thread has a separate XDATA reservation.

The compiler chooses the stack layout after placing ordinary objects
and reserving the main stack.

* **Resident stacks.** If the remaining upper IDATA fits every worker,
  each gets `StackBytes` at `StackBase`, including room for nested
  interrupts. Look for `Scheduler.Resident` in the JSON map or separate
  worker stacks in the HTML listing. Each XDATA image holds the optional
  shared frame area and one saved stack pointer. Switch time stays
  constant as call depth changes.
* **Swapped stacks.** If any worker would exceed the available space,
  all threads share a hardware stack sized for the deepest call path
  plus nested interrupts. Each XDATA image includes the optional shared
  frame area, a stack length byte and space for the call depth plus
  18 bytes for a voluntary call interrupted by a tick, the interrupted
  PC, registers and SFR page. Ordinary handlers can interrupt transfers.

See [scheduler verification](development/threads.md) for the safety
checks and timing measurements.
