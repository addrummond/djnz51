# Scheduler verification

For application setup, see [choosing slots and supplying ticks](../threads.md).
Start with the simulator probes below. Compare [switch latency](#timing-probes)
and [C11 behavior](#c11-coverage) separately. The [SB1](#hardware-check)
and [Busy Bee](#busy-bee-hardware-probes) sections require real boards
and replace the application when flashed.

Run the public firmware probes from the repository root.

```sh
mise exec -- go test ./internal/mcs51 -run '^TestThread' -count=1 -v
```

The EFM8LB1 [fixtures](../../benchmarks/threads) expect the simulator
test driver to supply timer requests. The SB1 hardware probes below
configure their own timers.
`TestThreadToken` checks ten exchanges, a joined result of 42 and a
tick-disabled control that stalls on the first exchange.
`TestThreadInterruptWindows` forks execution at every instruction boundary
from the first dispatch through completion and independently injects
pending ticks and a higher-priority source. Check the recursive result,
page state, handler count and maximum SP. `TestThreadClock` uses a fixed
24,500-clock grid and delays the first service until three overflows have
coalesced. Seven overflows deliver five ticks with no accumulated phase
shift. The five-tick quantum expires once. A tick inside the slice takes
89 simulated clocks in this three-slot fixture.

`TestThreadTimingImage` compares the entire linked image of a timer
reload calculated from a tick rate defined in another file with the
image using the literal reload value. Both should be byte-identical.
`TestThreadTimingDefinitions` checks missing, duplicate and out-of-range
definitions and the upper bounds of both settings.

## Stack and interrupt invariants

[The runtime](../../internal/mcs51/runtime/threads.c) publishes a fresh
slot only after saving its callback and argument. First dispatch starts
at its dedicated root with an empty hardware stack. All subsequent
dispatches restore a saved PC. The compiler specializes each root before
recursion lowering. [Placement](../../internal/mcs51/frames.go) bounds
call depth after inlining. Arithmetic and outlined helpers can use
one return address within the reserved depth. For a shared function
every incoming slot must have room. The outliner excludes the tick
handler and the dispatcher and never nests new calls. [The independent graph walk](../../internal/mcs51/interrupt.go)
checks the frame ranges, image sizes and nested stack reservation.

[The switch](../../internal/mcs51/threads.go) saves PSW, ACC, B, DPTR,
R0–R7 and paging state. A voluntary call provides the same two-byte PC
as hardware interrupt entry. On tick expiry, with EA clear, a call to
a RETI stub leaves the interrupted PC intact and restores hardware
paging before capturing the outgoing page. The guard is live before
EA is set. The copy loops use registers and no stack temporaries.
SP covers the outgoing image throughout the save and the incoming image
before the first restore write. Nested handlers push above the protected
range. A tick while busy still advances sleepers and the incoming slice.
If the slice expires another switch can occur on the next tick after
restore. The dispatcher clears the guard with EA masked and returns
through RET. Keeping the same slot skips both copies.

Lowering marks voluntary switch and blocking calls as preserving
registers. Both register liveness passes and the carry analysis pass
live values through to the resumed instruction. A normal C wrapper
still follows the usual calling convention. The linker omits private
join results and waiter records when no join is reachable, and omits
detach flags when no detach is reachable.

Placement checks the unused tail of upper
IDATA after ordinary allocation. Each worker needs its own call depth
plus the switch, helper and interrupt allowances. Main keeps the full
stack reservation. The fit check takes linear time in the slot count
and adds no search candidates. A successful fit replaces each XDATA
stack length and payload with the absolute SP. The dispatcher changes
SP in one instruction, so an interrupt always runs on a complete stack.
A fresh worker starts at its own empty SP even when reusing a slot.

`TestThreadSwitches` covers three slots and slot reuse.
`TestThreadInterruptWindows` injects interrupts across recursive switches
with both layouts. `TestThreadResidentFallback` checks an exact fit and
a one-byte shortfall. `TestThreadPrivateWindow` checks the sixteen-slot
case that requires swapping.
`TestThreadContention` checks that two waiting producers split twelve
signals evenly and that relocking a mutex before a waiter runs does
not give that waiter priority over a second blocked slot.

With two slots the scheduler reserves one XDATA buffer sized for the
larger image. When swapping stacks, each byte passes through `MOVX A,@DPTR`,
`XCH A,@R0` and `MOVX @DPTR,A`. The dispatcher stores the outgoing
length and exchanges the larger of the two live stack lengths. It raises
SP before writing a longer incoming stack and lowers SP only after
the exchange. Extra bytes beyond the saved length are ignored. A fresh
slot skips reading the length and starts with an empty stack. Large
differences in stack depth can increase the amount of padding exchanged.

## Sharing thread code

[The backend](../../internal/mcs51/threadshare.go) compares the ordinary
per-slot image with one that merges matching functions from the leaves
up. Interrupt roots stay separate. Each instruction must match after
renaming private locals and redirecting calls. Different TLS references,
user assembly, recursion and functions that expose addresses into
their frame prevent merging. Compiler atomics, scheduler locks and the
semihosting trap may merge when their instructions and bindings match.

Identical addresses of static objects can be used by shared bodies.
For a helper indexing one thread-local byte array, the compiler also
[tries an extra pointer argument](../../internal/ir/thread_arrays.go).
The caller supplies its own array and the backend checks all incoming
memory spaces. This leaves the array in its slot and allows the code
to share a frame. The comparison includes the calls and pointer setup.

Shared functions use a common region of direct RAM below the scheduler
state. Each saved image includes a copy of this region in XDATA
immediately before the stack length byte. The dispatcher transfers
the region on a change of slot. Shared locals must remain in this region, so the spill
pass leaves them in place. The compiler rejects a candidate that exceeds
the available memory and compares linked flash sizes including the copy
loops. Measure tick timing with the chosen image because transfer cost
grows with the size of the region.

If no layout fits, the compiler can overlay entire private call graphs
without merging their code. The largest frame range sets the copy size
for all slots. Locals whose addresses are taken or passed as known
pointer bases get stable storage outside the window, including all
members of an exposed aggregate. Interrupt frames remain separate.
`TestThreadPrivateWindow` exercises cross-thread writes to a suspended
caller's array with sixteen slots and both switch modes.

`TestThreadSharedFrames` exercises nested shared calls in three slots,
with yields, injected interrupts, independent TLS and an XDATA limit
that forces the permanent-frame layout.

## Timing probes

`TestThreadLatency` links the token example with
[reserve.c](../../internal/mcs51/testdata/threads/reserve.c) to force
stack swapping. It uses two synthetic equal-depth stacks and a single
XDATA buffer, polling both priority levels at every instruction boundary.
Values are simulated CIP-51 clocks. Entry latency includes interrupt
acceptance. These are bounds for this probe, not for arbitrary C handlers.

The compact loops copy one byte per iteration. A two-byte fixed frame
can use straight-line saves and restores at the same size. In-place
exchange costs one extra byte, so it keeps the loop. The tests link
[a hot declaration of the tick handler](../../internal/mcs51/testdata/threads/hot.c)
to exercise paired stack transfers and fixed frames in groups of up to
four. A partial group runs first. The frame length is known at link time.
The stack length is read at dispatch. Both paths protect the same stack
range and allow interrupts throughout the transfers.

| Live bytes per image | Default clocks | Hot clocks | Longest masked interval | Equal priority entry | Higher priority entry |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 16 | 408 | 391 | 33 | 92 | 43 |
| 17 | 421 | 405 | 33 | 92 | 43 |
| 32 | 616 | 575 | 33 | 92 | 43 |
| 63 | 1019 | 934 | 33 | 92 | 43 |
| 64 | 1032 | 943 | 33 | 92 | 43 |

The two-slot token image uses 720 bytes of flash by default and 732
with a hot tick handler. Both reserve 62 bytes of direct RAM and 43 bytes
of stack. The last three columns apply to both modes.
`TestThreadResidentLatency` measures 185 clocks at 16, 17 and 20 live
bytes with the same interrupt bounds. That image uses 692 bytes of flash.

`TestThreadFrameLatency` starts at `@dispatch` after the interrupt
wrapper has saved registers. For the BB3 digits example with a 47-byte
frame and two 16-byte stacks, switching from main takes 935 simulated
clocks by default or 816 with a hot tick handler. The test also checks
both directions with unequal stack lengths.

For end-to-end costs use the period-zero rows of `TestThreadSwitches`
and `TestThreadProducer`. They include startup and use voluntary switches
to make results independent of injection frequency. Each pair below
gives the default and hot results. RAM reservations match across modes.
The driver also runs the same workloads with periodic timer requests.

These fixtures fit resident stacks. The stack column includes main and
the worker.

| Fixture | Simulated clocks | Flash bytes | DATA bytes | Stack bytes | XDATA bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ping-pong | 11522 / 11522 | 696 / 696 | 61 | 80 | 1 |
| Deep calls and recursion | 3887 / 3887 | 1008 / 1008 | 111 | 128 | 2 |
| Producer and consumer | 20496 / 19632 | 1078 / 1095 | 100 | 90 | 24 |

Linking the same fixtures with `reserve.c` forces swapping. The 60
additional IDATA bytes are separate from the stack column. Clearing
them at startup adds 300 clocks to each run.

| Fixture | Simulated clocks | Flash bytes | DATA bytes | Stack bytes | XDATA bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ping-pong | 28224 / 26904 | 724 / 736 | 61 | 41 | 25 |
| Deep calls and recursion | 6131 / 5951 | 1033 / 1045 | 111 | 66 | 34 |
| Producer and consumer | 25700 / 24428 | 1106 / 1135 | 100 | 45 | 52 |

## C11 coverage

The [portable probes](../../internal/mcs51/testdata/threads/portable)
share the same predicates on Linux and the simulated target.
`TestThreadPortable` runs each without injected ticks and with requests
every 487 and 1,567 instructions. The result byte is 42 on success or
the failing line number with the high bit set. On a Linux host with
C11 threads, run the same checks at both optimization levels.

```sh
set -e
cd internal/mcs51/testdata/threads/portable
tmp=$(mktemp -d)
for src in *.c; do
  for opt in 0 2; do
    cc -std=c11 -pthread -O"$opt" "$src" -o "$tmp/test"
    timeout 10 "$tmp/test"
  done
done
```

| [C11 draft](https://www.open-std.org/jtc1/sc22/wg14/www/docs/n1570.pdf) | Probes and properties |
| --- | --- |
| 7.26.1 | Header, result codes, initialization constants and thread feature macro across the portable fixtures |
| 7.26.2 | `once` races two callers and yields inside the initializer before publication |
| 7.26.3 | `signal`, `broadcast`, `deadline`, `producer` cover signal with and without waiters, two waiters, timeout, relocking and destruction |
| 7.26.4 | `mutex`, `deadline`, `signal`, `timed` check recursive depth, contention, trylock, timed acquisition and expiry |
| 7.26.5 | `publication`, `atomic`, `sleep`, `pool`, `calendar` and `TestThreadTermination` cover identity, argument visibility, return and exit, join, detach, exhaustion, yield, sleep and shutdown |
| 7.26.6 | `keys`, `destructor`, `tss` check isolation, null destructors, deletion, repeated cleanup and slot reuse |
| 5.1.2.4, 6.2.4, 6.7.1, 7.17 | `atomic`, `publication`, `storage`, `tls`, `TestThreadExternalTLS` and `TestThreadDiagnostics` cover release/acquire, shared automatic objects, per-slot initialization, linkage and invalid declarations |

These are executable checks of selected guarantees. They cannot establish
all permitted memory orderings or certify hosted C11 conformance. The
target has one immutable floating-point environment, no signals and no
hosted process cleanup. The calendar probes supply deterministic readings
on target and use the system clock on Linux. The tick-only variant is
tested separately with injected interrupts.

## Hardware check

Build [the SB1 example](../../benchmarks/threads/sb1.c) with two slots.
This selects a 1,000 Hz tick and a one-tick quantum.

```sh
djnz51 -target efm8sb10f8g -max-threads 2 -html -o sb1.hex benchmarks/threads/sb1.c
```

Follow the [preflight checks](../hardware.md#before-writing-flash).
Before programming, inspect the complete linked image, including startup,
for pin access and external memory transfers.
Use only internal Timer 2, on-chip XDATA and C2 RAM inspection. Locate
`done`, `exchanges`, `ticks` and `token` in the exact image's map.
Expect 42, 32, a nonzero tick count and zero respectively. The tick
count depends on execution timing. This checks hardware preemption
without using pin output or claiming a hardware cycle measurement.

For longer runs use the SB1 reset clock, quantum one and the same
whole-image review. Read results from the exact image's map over C2.
All successful probes stop their timers and set `done` to 42.

* [Endurance](../../benchmarks/threads/endurance.c) uses three slots,
  Timer 2 with a nominal 2,170 Hz jittered tick and higher-priority
  Timer 0. Confirm that IDATA 0xfe lies above the stack and all allocated
  objects. Expect 333,334 rounds, checksums 0x59e7, 0x6ffd and 0x8613,
  `turn` zero, `nested` one, `guard` 0xa5 and IDATA 0xfe equal to 0x5a.
  Each complete round needs three different contexts. The busy waits
  contain no yields. A tick count alone cannot establish switch count.
* To sweep fixed intervals add `-D ROUNDS=1024UL -D PERIOD=2500`.
  Repeat with 1500, 1000, 850 and 750 clocks. The firmware defines
  `djnz51_tick_hz` as 2,500,000 divided by the period, rounded down.
  Timer 0 stays stopped.
  Expect 0xfe00, 0x0200 and 0x0600. Compare ticks per round to identify
  how much foreground progress remains at short periods.
* [Stress](../../benchmarks/threads/stress.c) uses two slots and 1,000 Hz.
  It validates each of 4,096 ordered transfers through a single-entry
  buffer. Build again with `-D LIFECYCLE=1` for alternating detached and
  joined workers. Each worker checks its fresh TLS value after yielding.
  Both variants require `progress` equal to 4,096 and nonzero `ticks`.

## Floating-point preemption and serial output

Build the [two-thread digits example](../threads.md#computing-e-and-π-on-two-threads)
and capture raw UART bytes from reset through the final `Done.` line,
including its CRLF. Run the checker from the repository root.

```sh
python3 benchmarks/threads/check_digits.py < capture.bin
```

The checker compares each line against the truncated host constants.
It checks alignment, the two-place lead limit and the final `Done.` line.
It rejects missing or extra output. If you set `max_places` to 6 in `digits.c`,
pass `--places 6` to the checker.
`TestThreadStressImages` checks that the firmware links on the SB1.

## Busy Bee hardware probes

Use the [SLSTK2022A in MCU mode](../hardware.md#slstk2022a-busy-bee-starter-kit).
These programs use the nominal 49 MHz internal oscillator. The ring
and throughput probes stop in a loop with interrupts disabled. Flashing replaces the application. Read
the results after completion with C2. Inspect `Locations` in the matching
HEX map for addresses and memory spaces. DATA and IDATA use `-iram`,
XDATA uses `-xram`, and multi-byte values are little-endian.

### Preemption and interrupt nesting

```sh
djnz51 -target efm8bb31f64g -max-threads 16 -o ring.hex benchmarks/threads/bb3.c
djnz51 c2 flash -target efm8bb31f64g ring.hex
sleep 85
djnz51 c2 debug -iram 0:256 -xram 0:64
```

Each slot waits for its turn, checks its SFR page, updates a private
checksum and passes the token. Timer 2 varies the low reload byte and
requests a nested chain through Timer 0, Timer 1 and the UART interrupt.
The UART flag is raised in software. Timer 0 also runs independently.
The ring never yields. Worker exits and joins can switch voluntarily.

Expect `done` = 42, `nested` = 1 and roughly one tick per handoff.
For slot i, the 16-bit value `sums[i]` must equal
`(ROUNDS * (ROUNDS - 1) / 2 + i * ROUNDS) mod 65536`.
For `done`, zero means unfinished, 96 means nesting was unconfirmed, 97 indicates
a join or result error, 98 indicates a creation or slot error, and
99 indicates a page mismatch. Defaults are 50,000 rounds and 10 kHz.
Try `-D HZ=20000` or `-D HZ=30000` and adjust the wait accordingly.

### Foreground throughput

```sh
djnz51 -target efm8bb31f64g -max-threads 2 -D HZ=5000 -o rate.hex benchmarks/threads/bb3_rate.c
djnz51 c2 flash -target efm8bb31f64g rate.hex
sleep 2
djnz51 c2 debug -iram 0:128
```

Two threads increment independent volatile 32-bit counters. Require
`done` = 42 and both counters nonzero. Compare `a + b` over HZ timer
interrupts at 1, 5, 10, 20 and 30 kHz, with and without a hot declaration of `tick`.
This measures useful work per fixed tick count. Timer rounding, missed
interrupts and code layout can affect comparisons. Avoid stopping the
board during the timed interval.

### Floating-point preemption

The BB3 build uses `float24_t` for both series and sends output over
the kit's virtual serial port. Capture from reset through the
final `Done.` line, including its CRLF.

```sh
djnz51 -target efm8bb31f64g -max-threads 2 -o digits.hex benchmarks/threads/digits.c
djnz51 c2 flash -target efm8bb31f64g -console -duration 40s digits.hex > capture.bin
python3 benchmarks/threads/check_digits.py < capture.bin
```
