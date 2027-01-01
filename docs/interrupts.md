# Interrupts and stack bounds

Use one of two ways to bind handlers in a program.

* Use a [source attribute](#firmware-managed-vectors) for device-specific
  vectors or when firmware controls when interrupts start. This is the
  mode for [thread scheduling](threads.md#supplying-the-tick).
* Use [`-irq`](#compiler-managed-vectors) to enable one or more of the
  five classic sources before `main`. Try it with the timer example below.

Use [atomics](#atomics) when handlers and foreground code update the
same data. Check the [stack reservation](#register-banks) after changing
priorities or adding a handler.

## Priority levels

Run `djnz51 -list-targets` to see the number of priority levels per target.
Priorities start at 0, the default. A larger number can preempt a smaller
one. The classic, EFM8SB1 and EFM8UB2 profiles have two levels, 0 and 1.
EFM8BB3, EFM8LB1 and EFM8UB1 have four levels, 0 through 3. The compiler
checks both source attributes and command-line bindings against
the selected target.

## Firmware-managed vectors

Put `[[djnz51::interrupt(N)]]` before an external `void(void)` definition.
The EFM8SB1 profile accepts vectors 0 through 21 except 13 and 18.
EFM8BB3, EFM8LB1 and EFM8UB1 accept 0 through 19. EFM8UB2 accepts 0 through
16 and 18 through 20. Several peripherals have
different vector numbers across families.
Use the interrupt number or a named vector from `<device.h>`.
For example, `TIMER1_VECTOR` expands to 3 and selects the entry at 0x001B.

```c
#include <stdint.h>
#include <device.h>

volatile uint8_t ticks;

[[djnz51::interrupt(TIMER1_VECTOR)]] void timer_tick(void) {
    ++ticks;
}
```

Firmware controls interrupt delivery and acknowledgement. Configure the
device before enabling interrupts. djnz51 preserves accesses to shared globals
and emits the vector jump, register saves and RETI. Handlers using
[paged registers](peripherals.md#sb1-sfr-pages) must select the appropriate
page and restore the interrupted program's SFRPAGE before returning.

The optional second argument declares hardware priority. For example,
`[[djnz51::interrupt(TIMER1_VECTOR, 1)]]` tells the compiler that Timer 1
can preempt a low-priority handler. This attribute emits no device setup.
Set the corresponding device priority bits before enabling delivery.
Keep those settings consistent with the declarations while interrupts
can run. A register bank number in another compiler's ISR declaration
doesn't tell you the hardware priority. Check the device setup when porting.

### Priority warnings

djnz51 warns when it can tell that both EA and a source are enabled and
the configured priority differs from the handler's declaration. For example,
on BB3, setting bit 7 of EIP1H on page 0x10 with bit 7 of EIP1 clear gives
Timer 3 priority 2. Declare the handler with `[[djnz51::interrupt(14, 2)]]`
if that is the intended setting. A wrong declaration can let nested handlers
overwrite each other's registers or local variables.

The check follows direct calls from `main`, starting with reset settings.
It tracks SFR pages, bit writes and masked updates. You can configure the
bits in any order while delivery is disabled. The analysis is bounded and
can miss changes made in handlers, assembly or complex control flow. It
skips unknown levels. The [simulator](simulator.md#interrupt-priority-warnings)
also checks the priority when a modeled interrupt actually fires.

Choose one mode for the entire program. Source attributes and `-irq`
cannot be combined.

## Compiler-managed vectors

Bind an external `void(void)` definition to a vector with a repeatable
`-irq number[:priority]=handler` option. The definition can be in any input
file. For example, `-irq 1=tick -irq 3:1=capture` lets Timer 1 interrupt
Timer 0. Priority 0 is the default. On SB1, priority 1 is high.
Save this program as `timer.c`.

```c
#include <stdint.h>

volatile uint8_t ticks;
volatile uint8_t observed;

void tick(void) {
    ++ticks;
}

void main(void) {
    while (true) {
        observed = ticks;
    }
}
```

```sh
djnz51 -target efm8sb10f8g -html -irq 1=tick -o timer.hex timer.c
```

The compiler enables interrupt delivery. The timer itself is stopped.
You can trigger one interrupt in the [simulator](simulator.md).

1. Open `timer.hex.html`, select **Simulator** and set a breakpoint on
   `observed = ticks;`. Click **Run** to reach the loop after startup.
2. Set a breakpoint on `++ticks;`. In **Go to symbol**, choose `TCON`.
   Write hex `20` to set the Timer 0 overflow flag.
3. Resume to the handler. Continue back to the loop and inspect `ticks`.
   It should be `01`. Step through the copy to see `observed` change too.

On hardware, configure the timer, clock and any pin routing in firmware.

| Number | Address | Classic source | Handling |
| ---: | ---: | --- | --- |
| 0 | 0x03 | External 0 | Falling edge |
| 1 | 0x0b | Timer 0 | Hardware acknowledgement |
| 2 | 0x13 | External 1 | Falling edge |
| 3 | 0x1b | Timer 1 | Hardware acknowledgement |
| 4 | 0x23 | Serial | Clear RI and TI before the C call |

The serial binding provides a combined notification. It cannot distinguish
receive and transmit events or deliver individual bytes. Multiple pending
events can coalesce. Validate delivery and timing on hardware.

Startup assumes reset state. It establishes SP and initializes storage,
sets IP from the declared priorities and enables the configured sources and EA immediately
before entering main. A pending interrupt may run before main's first
statement. With no bindings, the compiler emits no interrupt setup.
Both normal and trial builds keep vector jumps at their hardware addresses.

## Critical sections

Use `djnz51_irq_save()` and `djnz51_irq_restore()` for a short sequence
that must run without interruption. For example, take a snapshot of a
counter updated by an interrupt handler.

```c
#include <stdint.h>
#include <djnz51.h>

volatile uint16_t count;

uint16_t take_count(void) {
    const bool enabled = djnz51_irq_save();
    const uint16_t snapshot = count;
    count = 0;
    djnz51_irq_restore(enabled);
    return snapshot;
}
```

Restore the saved value on every exit path. Nested calls work when each
level restores its own value in reverse order. Keep the masked interval
short and avoid blocking or yielding inside it. Masking cannot prevent
hardware from updating a peripheral. For a single pending flag, see
[`djnz51_test_and_clear`](facilities.md#8051-intrinsics).

## Atomics

Use `_Atomic` or the types in `<stdatomic.h>` to share RAM between the
foreground and handlers. For example, a timer can count events while the
foreground drains the counter in one operation.

```c
#include <stdint.h>
#include <stdatomic.h>

static _Atomic uint16_t pending;

[[djnz51::interrupt(1)]] void tick(void) {
    ++pending;
}

uint16_t take_ticks(void) {
    return atomic_exchange(&pending, 0);
}
```

Initialize the counter and configure the timer before enabling delivery.
An event arriving during the exchange is counted on one side of the
exchange or the other. A separate read and assignment to zero would leave
a window for losing an increment. The counter can wrap, and multiple
hardware events may still coalesce into a single pending interrupt.

### Operations and ordering

* Ordinary reads and assignments are atomic loads and stores. Compound
  assignments and increments perform one read-modify-write. For example,
  `++pending` is atomic as a unit. In `pending = pending + 1` the load and
  store are separate operations.
* Use `atomic_init` before sharing an object. Initialization itself has no
  exclusion guarantee. The header also provides `ATOMIC_VAR_INIT`,
  `ATOMIC_FLAG_INIT`, load, store, exchange, compare-exchange, integer fetch
  operations, pointer fetch-add/subtract, flags and lock-free queries.
  Weak compare-exchange uses the strong implementation. Failure writes
  the observed value back to the caller's expected object.
* All six memory orders receive sequentially consistent ordering on this
  single-core target. Both fences enforce compiler ordering and emit no
  instructions. The compiler checks literal and named orders. Supply a
  valid order when computing it at runtime. For example, a load cannot use
  release ordering and a failed compare-exchange cannot use an order
  stronger than success.
* Byte loads and stores need only one access to shared storage.
  `atomic_flag` uses internal RAM so test-and-set can use a single
  `XCH A,@R0`. Static flags and records containing
  them require DATA. Clear with `atomic_flag_clear`.
  Avoid spinning in a handler waiting for foreground code to clear a flag.
  The foreground cannot run until the handler returns.
* Other read-modify-write operations, multi-byte transfers and aggregate
  copies use interrupt masking. The ordinary `ATOMIC_*_LOCK_FREE` macros
  are zero because some operations on each type require masking.
  `atomic_is_lock_free` reports true for flags. Large copies and expensive
  arithmetic can increase worst-case interrupt latency. Compute arguments
  outside the critical section and keep shared objects small.

### Interrupt safety and limits

`JBC EA` captures and clears the global enable in one instruction.
The exit sequence restores just that bit, leaving individual enables alone.
An operation entered with interrupts disabled leaves them disabled.
The same code works inside a handler. Restoring EA there allows pending
requests to remain eligible, but the CPU defers equal-priority handlers
until `RETI`. A higher-priority handler can preempt a lower-priority
handler outside the masked interval. Masking protects against maskable CPU
interrupts only. It cannot stop DMA or hardware updates to peripherals.

The supported types include integers, booleans, real floating types,
object and function pointers and fixed-size structs and unions within the compiler's
usual type limits. Load an atomic aggregate into a private copy before
reading its members. A regular struct can contain atomic fields, including
flags, atomic aggregates and arrays of atomic integers. Generic operations evaluate a
computed address such as `values + index++` once.

Use `_Atomic(int *)` for an atomic pointer, `atomic_int *` for a pointer
to an atomic integer, and `int * _Atomic *` for a pointer to an atomic
pointer. Static initializers can use compatible address constants.
Floating-point load, store, exchange and compare-exchange preserve
the storage representation. Compare-exchange distinguishes signed zeros.
For a callback typedef such as `typedef void (*Hook)(void);`, declare
`_Atomic(Hook) hook;` to update the selected function atomically.
Load the pointer once into a local `Hook` before testing and calling it.
An exchange returns the prior callback. A failed compare-exchange
copies the observed callback into the expected argument. The atomic
operation protects the pointer transfer, leaving the callback body
outside the critical section.

Use integer types for arithmetic fetch operations. Atomic bit-fields,
peripheral registers and arbitrary pointer casts are outside this subset. For preemptive scheduling see [C11 threads](threads.md).

## Storage model

The foreground and one handler per active priority can have live frames
at once. Each active priority has its own frame area above the preceding
context. Unused levels consume neither frame space nor stack. Handlers at the same priority share that area
because the CPU defers them until RETI. Changing priorities at runtime
can corrupt overlaid frames and invalidate the stack bound.

An ordinary function can be called from main and any number of handlers.
The compiler specializes the reachable calls for each entry point, including
calls through function pointers. Each specialization has private parameters,
automatic locals and [recursion save arrays](compiler.md#recursion). This
can increase flash and RAM use. Calls to interrupt handlers are invalid.

File-scope objects and function-local `static` objects still have a single
identity. For example, a static counter in a helper called by main and an
ISR needs the same synchronization as a global counter.

Use [atomics](#atomics) for indivisible updates or `volatile` for shared
state with a separate synchronization protocol. The compiler checks
scalar fields independently and treats a mutable array as one object.
Volatility preserves accesses. Multi-byte reads can still tear, and
read-modify-write sequences can lose updates. The [Timer 0 example](#compiler-managed-vectors) uses
one writer and byte-wide snapshots.

## Register banks

The foreground normally uses bank 0. For each active priority djnz51 compares
saving working registers in bank 0 with reserving eight bytes of DATA for
a separate bank. It retries placement and linking on the selected call
graph and keeps a banked alternative only for a smaller fitting image.
Up to three priorities can each have a dedicated bank. Other priorities
use bank 0 with register saves. The search tries each subset of up to
three levels that would otherwise save working registers. Handlers at
the same priority share their selection. Unused banks remain available
for ordinary DATA.

A byte variable can occupy an unused register in a dedicated interrupt
bank. The handler can access it as a register and other code uses its
DATA address. The JSON map lists these addresses under `BankBytes`. The
HTML memory map shows the variables under **Shared slots** and counts
each physical byte once.

For a run of stores to DATA in an unreserved bank, the compiler can
select that bank temporarily and restore bank 0 after the last store.
Interrupts can still run between stores. Use the usual synchronization
when a handler must see a consistent multi-byte value.

Each wrapper saves PSW and ACC, plus any of B, DPL and DPH that the
handler or its callees may change. A handler using bank 0 also saves
the working registers it can overwrite. The entry code selects the
appropriate bank even if the high-priority interrupt arrived partway
through the low-priority prologue or epilogue. Restoring PSW restores the
interrupted bank. Leave PSW bank bits under compiler control, including
in [inline assembly](inline-assembly.md). Firmware-managed
handlers can save extra registers to share a restore sequence. The map
lists the direct addresses in push order under `Interrupts[].Saved`.
Registers are restored in reverse order before RETI. The stack bound
conservatively reserves two hardware PC bytes, up to 13 saved bytes,
two bytes for the C call and two per nested call. A dedicated bank reduces
the save budget to five bytes. Add the largest stack cost at each active
priority to the deepest foreground path, plus the shared helper allowance.
A returning main also needs its startup call's return address. The compiler
keeps static frames below 0x80. The hardware stack starts at `RAM` in
direct memory or at the map's nonzero `StackBase` in upper IDATA.

The JSON map lists each handler's vector, address, `Priority`, `Bank`,
half-open frame range, stack cost and deepest call path under `Interrupts`.
The HTML memory map shows the reserved banks and each handler's selection.
The top-level `Stack` includes preemption. `StackPath` lists the foreground
path followed by the deepest handler path at each active priority, low
before high.
