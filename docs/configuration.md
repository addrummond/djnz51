# Compile-time configuration

For a complete SB1 package pinout, use [board configuration](board.md).
For individual registers, build a plan in ordinary local C objects. Apply it with explicit hardware
operations. This lets the optimizer remove the planning work while keeping
the number and order of volatile accesses under programmer control.

```c
#include <board/gpio.h>

void main(void) {
    struct gpio_p0_plan plan = {0};
    gpio_p0_output(&plan, 2);
    gpio_p0_output(&plan, 5);
    gpio_p0_apply_page0(plan);
}
```

Save the example as `pins.c`. Build it for an SB1 and inspect the
instructions in `pins.hex.html`.

```sh
djnz51 -target efm8sb10f8g -html -o pins.hex pins.c
```

This example assumes SFR page 00. The two pin requests produce the
mask `(1 << 2) | (1 << 5)`, or `0x24`. The body needs only two updates and a
return. Open the HTML listing and click the source links for either
update to see the builder calls that supplied its mask.

```asm
ORL P0MDOUT, #0x24
ORL P0SKIP,  #0x24
RET
```

The [GPIO guide](gpio.md) covers open-drain and push-pull modes, crossbar
skip masks and saving the SFR page. The [Timer 1 and UART0 guide](serial.md)
shows how to search for a divisor using integer arithmetic and reject
inaccurate baud rates. Both libraries ship with the compiler.

## Checking a result

Include `<djnz51.h>` and use `djnz51_consteval_assert` inside a function to
require a known, nonzero result. A false or unresolved condition is a
build error. The statement emits no runtime check and is independent of
`NDEBUG`. Use a side-effect-free condition. The requirement applies to
the value and does not authorize discarding observable effects.

```c
#include <djnz51.h>
#include <board/serial.h>

void main(void) {
    uint16_t plan = uart0_plan(24500000UL, 115200UL, 5000UL);
    djnz51_consteval_assert(plan != 0, "No UART divisor within tolerance");
    djnz51_consteval_assert(timer1_reload(plan) == 0x96);
}
```

The optional second argument is a string literal. A known false condition
reports `compile-time assertion failed`. If evaluation cannot prove the
condition, the compiler reports `cannot establish compile-time assertion`.
The message stays out of the firmware.

The macro forwards to the compiler statement `__djnz51_consteval_assert`.
On a host without `__DJNZ51__`, it expands to `((void)0)` and ignores both
arguments. Use separate host tests for the planner. The bundled Clang
analysis mode checks the condition's type without enforcing its value.

A helper can check its parameters after specialization, even when they
would be invalid in a C `static_assert`. Each reachable use
must allow the compiler to prove the assertion. Unreachable functions do not
need valid configurations. C integer constant expression rules still
apply to array dimensions, enumerators and static assertions.

## Where evaluation works

- Put construction and application together at the beginning of a function.
  A board setup function can be called after runtime initialization.
  Unknown branches and loop entries can stop propagation in the caller.
- A call with known inputs can itself use branches, loops, nested calls,
  immutable tables, local arrays and nonescaping pointers to local
  objects. Initialize every field before reading it. Aliased pointers must
  refer to storage the evaluator can track. Physical addresses are unknown.
- Small scalar helpers can leave some inputs unknown when the known
  arguments determine the path. For instance, a set/clear helper can
  reduce to a single register operation with a constant mask.
- Volatile data, mutable global state, assembly and recursion generally
  prevent evaluating a call. A small apply helper may still specialize
  while emitting its SFR reads and writes in order. Arbitrary runtime
  pointer accesses, unions and escaping plan storage can prevent folding.
- Work is bounded per program. An ordinary call can stay in the image
  when evaluation fails or the original image is smaller. Use a
  requirement to reject an unresolved plan and compare the final listing
  with direct C when the exact instruction sequence matters.

If the planner survives in the listing, first check which arguments are
known at the call. Move any volatile reads to the apply step and try
a [compile-time assertion](#checking-a-result) on the expected mask.
A failing assertion distinguishes an unresolved value from a choice to
keep a smaller call.

## Hardware boundaries

Two assignments to a volatile register still mean two writes, even when
both values are constants. Combine changes in a local plan and choose
which hardware operations to perform in the apply step. Full-byte writes
require ownership of every bit. Read-modify-write requires a register
whose read and write semantics make that safe. Preserve required unlock
sequences, page selection and flag handling. Applying a plan is not
atomic. Coordinate shared registers with interrupt handlers.

## Publishing metadata

Include `<djnz51.h>`. The statement
`djnz51_metadata(schema, group, item, field, value);` adds a fact to
the JSON map and the **Configuration** panel of the offline listing.

```c
#include <djnz51.h>

static void publish_levels(unsigned char mode) {
    for (unsigned char i = 0; i < 4; ++i)
        djnz51_metadata("levels.v1", mode, i, "offset", i - 1);
}

void main(void) {
    publish_levels(0);
}
```

Use nonempty literal strings for the schema and field. The other
operands must be side-effect-free integers known during partial
evaluation. Compute helper results before publishing them. Calls,
volatile reads, updates and assignments inside operands are rejected.
Put planning loops in a helper called with known inputs. An unresolved
reachable publication fails the build even without `-html`. On a host
without `__DJNZ51__` the macro ignores its arguments.

The first four arguments form the key. Equal publications merge source
links. A different value, width or signedness for the same key is an
error. The map's `Metadata` array stores group, item and value as decimal
strings to preserve 64-bit integers, plus the value's width in bits,
signedness and source locations. The viewer displays arbitrary schemas
as tables and recognizes the [board library](board.md) pinout schema.
