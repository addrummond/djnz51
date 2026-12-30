# Porting C51 firmware to djnz51

Start with one production configuration. Record its source list, include
order, defines, interrupt vectors and memory map. Keep a working C51 build
for comparison. Use the same part number when compiling and
simulating, for example `-target efm8sb10f4g` with `djnz51` and `djnz51 sim`.
Use `-list-targets` to check memory limits and vector numbers. For a
project that supports both compilers, select djnz51
with `__DJNZ51__`. Check both sides of every `__C51__` guard. Look for branches
that select host tests, ASCII strings or bounds checks. Verify that the
device build uses the intended glyphs and tables.

## First build

Pass the production C files together. For example, for a two-file
project with headers in `include/`, run

```sh
djnz51 -target efm8sb10f4g -I include -D BOARD_REV=2 -html -o app.hex main.c display.c
```

Start with [register declarations](#bind-peripherals) and [memory
qualifiers](#let-djnz51-choose-ram-placement) if parsing fails. For a
link failure, check that every definition is in the source list and
that target guards select the right code. Use [Clang](clang.md) to
find implicit conversions and [`-measure-only`](firmware.md#measuring-flash-usage)
to size an oversized image.

## Check integer assumptions

djnz51 promotes bytes to 16-bit `int`. It guarantees two's-complement
conversion, arithmetic signed right shifts and [wrapping signed
arithmetic](compiler.md#integer-semantics) for addition, subtraction,
multiplication and negation in executable code. Check code that relies
on reduced-width promotions or on shifting negative values left.
Use unsigned operands when the same source must wrap portably.

## Check floating-point assumptions

C51 uses four bytes for both `float` and `double`. djnz51 uses four bytes
for `float` and six for both `double` and `long double`.
Check any binary protocols, saved calibration data and
record layouts that contain floating-point values. Use an explicit wire
format when the representations differ.

An unsuffixed literal such as `1.0` can pull six-byte arithmetic into a
`float` calculation. Use `1.0f` for single precision.

If four reliable decimal digits are enough, include `<float24.h>` and use
`float24_t` for compact three-byte values. Cast literals to the same type,
as in `x + (float24_t)1.0`. If `x` is a `float24_t`, using `1.0f` instead
would [promote the addition to 32 bits](floating-point.md#choosing-a-precision).

Review calls to math functions too. The [floating-point guide](floating-point.md) lists the
available library functions and compares flash and RAM costs.

## char is unsigned

Use `signed char` or `int8_t` for negative values. For example, a
`char` initialized to −1 becomes 255 on djnz51, so a test for `c < 0`
never succeeds. Check error sentinels, signed sensor readings and
descending loops. Keep a `getchar()` result in `int` until after
checking for `EOF`.

## Bind peripherals

For EFM8 firmware, start by replacing vendor register includes with
`#include <device.h>`. See [peripheral bindings](peripherals.md) for
coverage by family. SB1 includes field constants. On other families,
plan to supply many masks yourself. Replace vendor interrupt numbers with constants
such as `TIMER1_VECTOR`. Check accesses to read-only flags and paged
registers. Avoid including both sets of declarations in the same build.

If you need to keep a vendor header, leave it in the SDK.
Put a project-specific `si_toolchain.h` first on the include path. Map
`SI_SFR`, `SI_SFR16`, `SI_SBIT` and `SI_INTERRUPT` to djnz51 attributes.
Reuse the SDK's addresses, bit numbers and vector constants. Review the
adapter's placement and reentrancy assumptions before using it elsewhere.

Declare each hardware register or bit separately, outside any function.
These examples illustrate the syntax. Check the addresses against your device.

```c
#include <stdint.h>
#include <djnz51.h>

[[djnz51::sfr(0x90)]] volatile uint8_t P1;
[[djnz51::sfr(0xbd)]] const volatile uint16_t ADC;
[[djnz51::sbit(P1, 2)]] volatile bool LED;

[[djnz51::interrupt(3)]] void timer_tick(void) {
    LED = !LED;
    nop();
}

void main(void) {
    while (true) {}
}
```

* Replace `sfr` and `sfr16` with `[[djnz51::sfr(address)]]`. The type sets
  the width. Addresses run from 0x80 through 0xff. A 16-bit pair uses
  the low byte at the given address and the high byte at the next one.
  Check the peripheral's latch and access-order requirements. Use separate
  byte declarations when the device needs an explicit sequence.
* Replace `sbit LED = P1 ^ 2;` with the declaration above. The base can
  also be a numeric address, as in `[[djnz51::sbit(0x90, 2)]]`. It must be
  divisible by eight. The bit index runs from 0 to 7. For an absolute bit
  address such as 0x92, split it into base 0x90 and index 2.
* Declare every binding `volatile`. Add `const` for read-only access through
  that name. Check aliases separately, including bits of the same byte.
  Leave initial values out of the declarations. Perform device setup explicitly.
* Move `interrupt N` to `[[djnz51::interrupt(N)]]` on the function definition.
  Keep any prototype plain. Firmware configures enables, priorities and
  flag acknowledgement. For priority 1 use `[[djnz51::interrupt(N, 1)]]`
  and configure the hardware to match. Omission means priority 0.
  Check the [number of levels](interrupts.md#priority-levels) on the target.
  Drop `using` bank selectors. The compiler chooses register banks per priority.
  See [interrupts](interrupts.md) for the separate `-irq` mode and stack rules.
* Replace `_nop_()` with `nop()` from `<djnz51.h>`. Check the listing for
  timing-sensitive sequences.

## Let djnz51 choose RAM placement

Drop `data`, `idata` and `xdata` from ordinary variables and pointer
declarations. For example, change `unsigned char xdata buffer[64];` to
`unsigned char buffer[64];`. djnz51 considers accesses across the whole
program when deciding which objects benefit most from scarce direct RAM.
It can also [narrow pointers](compiler.md#pointer-model) automatically.

### Require a RAM region only when necessary

Use a placement attribute when hardware or an assembly routine requires a
particular memory space. For example, a routine that reads a buffer with
`MOVX` requires XDATA. For performance tuning, measure the whole image
before keeping a constraint. Forcing one variable into DATA can displace
another that benefits more from direct access.

```c
#include <stdint.h>

[[djnz51::data]]  uint8_t counter;
[[djnz51::idata]] static uint8_t samples[32];
[[djnz51::xdata]] alignas(2) volatile uint8_t buffer[64];
[[djnz51::xdata_at(0x20)]] uint8_t mailbox[8];
```

* `data` requires directly addressable internal RAM. `idata` requires
  **upper** internal RAM (0x80–0xff). `xdata` requires external data space
  within the selected device's allocatable range.
* Use `alignas(2)` for an even ADC buffer address. The requested alignment
  must be a power of two up to 65536. Use `xdata_at(address)` for a single
  object at a fixed byte offset, including zero. A fixed address must
  satisfy the alignment. The linker rejects overlaps and out-of-range
  allocations. Startup still clears XDATA through the last allocated
  byte, including gaps, and applies initializers. A fixed address does
  not preserve contents across reset.
* Put the attribute before the declaration. It applies to every object
  declared there, including entire arrays and records. Use it on RAM
  objects at file scope or on block-scope statics. An `extern` declaration
  can supply the constraint across translation units. Conflicting regions
  and insufficient space are compilation errors.
* On a pointer variable the attribute places the pointer itself. To
  constrain the destination, annotate the destination object. Pointer
  types and the optimizer's choice of pointer width remain independent.
* Keep `volatile` where hardware can change or observe the contents.
  Placement alone does not preserve accesses. Use [C operands in inline assembly](inline-assembly.md#ram-operands)
  so the compiler handles the address chosen for each build.

Remove any compatibility macros that erase `data`, `idata` or `xdata`
before using the corresponding attribute. The preprocessor expands these
tokens even inside `[[...]]`.

In the [HTML memory map](listing.md#memory-map), **Details** shows
`automatic` or a requirement such as `required XDATA`. The JSON map records
explicit region requirements in `RAMRegions`.

## Check portability warnings

The compiler warns when conditional compilation removes code from a
loop with a constant true condition and leaves its body empty. Check
the compiler guards. Intentional idle loops containing only comments
are quiet.

A narrower integer may lose a pointer's memory-space tag. Convert through
`uintptr_t` before deliberately extracting a peripheral offset. When
constructing a writable far pointer from an offset, include the correct
[space tag](compiler.md#address-encoding-and-limits). Widening the
integer alone cannot recover the tag.

## Review the parts that need a design decision

| C51 construct | What to check |
| --- | --- |
| `code` | Use `const` for read-only data. Eligible file-scope objects and block-scope statics default to [CODE](compiler.md#placement), including struct and wide integer tables. |
| `_at_`, located or uninitialized objects | For separately programmed constants use [`[[djnz51::code_at(address)]]`](compiler.md#externally-programmed-code). Check byte order. Use `[[djnz51::xdata_at(address)]]` for ordinary initialized XDATA. Check reset retention separately. |
| `reentrant`, `using` | Drop these keywords. The compiler [specializes helpers per interrupt context](interrupts.md#storage-model) and selects register banks. Review shared static state and inline assembly. |
| Mixed conditional operands | For a discarded `ready ? update() : 0` with a void call, use `if (ready) update();` or `ready ? update() : (void)0` inside an expression. |

For each assembly block, identify the input widths, carry chain, side
effects and timing constraints. Prefer a C expression when it captures the
operation. For example, to add the low byte of a reading to a three-byte
accumulator, declare `uint24_t total` and use
`total += (uint8_t)reading;`. Update the shared declaration, reset
and conversion together. Check byte order if anything observes the raw
storage. Test carries at 0xff and 0xffff and wraparound at 0xffffff.
For instructions that must remain explicit, see [inline assembly](inline-assembly.md).

## Verify the port

Build all production translation units together. Check the linked vector
addresses, RAM and stack bounds, flash span and any fixed reservations.
Compare observable behavior with the reference build, including interrupt
acknowledgement, port reads and writes, and startup. Record which tests ran
on a simulator and which ran on hardware. List any unresolved placement,
ABI or timing assumptions with the build results.
