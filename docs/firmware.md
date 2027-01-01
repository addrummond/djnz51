# Writing firmware with djnz51

* [Build a project](#build-a-project) or [run a first program without hardware](README.md).
* [Send output](#choose-a-console) over UART, C2D or semihosting.
* [Set up peripherals](#peripheral-registers) and [compute register settings](#compile-time-configuration).
* [Port C code](#porting-firmware), [check type widths](#data-layout) and [embed binary data](#embedding-binary-data).
* [Use inline assembly](#inline-assembly), [set up interrupts](#calls-and-interrupts) and [handle failed assertions](#runtime-assertions).
* [Measure flash usage](#measuring-flash-usage) and [manage cached builds](#build-cache).

## Build a project

Compile every C file in one invocation. Pass options first. From the
repository root, try a build with two source files and a shared header.

```sh
djnz51 -target efm8sb10f8g -html -o pixels.hex benchmarks/pixels/main.c benchmarks/pixels/pixels.c
```

The compiler finds [pixels.h](../benchmarks/pixels/pixels.h) beside the
sources. For a project with headers in a separate directory, add
`-I include`. Repeat `-I` to add more directories and `-D NAME=value` to
define macros for all files. List the sources explicitly if your shell
doesn't expand wildcards. There is no separate assembly or link step.

* Choose the exact part from `djnz51 -list-targets`. A family alias selects
  one particular part, which can have more flash or RAM than yours.
  Check the [target table](../README.md#supported-targets-and-memory-limits) and
  [device macros](peripherals.md).
* Use a dedicated output path ending in `.hex` and create its parent
  directory first. Before compiling, djnz51 removes any existing image,
  map and text listing at that path. It removes the HTML only with
  `-html`. After a failed build, an older HTML file may still be present.
* Open `pixels.hex.html` to [inspect the generated code](listing.md).
  `pixels.hex.map` records the target, addresses and memory use.
  `pixels.hex.lst` gives a plain text listing. Keep matching files
  together, especially for [semihosting](#semihosting).

## Peripheral registers

Use `<device.h>` for the selected EFM8 family. This EFM8SB1 example sets
the output mode and latch for P1.2 on SFR page zero.

```c
#include <device.h>

void main(void) {
    P1MDOUT |= P1MDOUT_B2__PUSH_PULL;
    P1_2 = true;
    __halt();
}
```

See [peripheral bindings](peripherals.md) for field masks, interrupt
vectors, indirect RTC registers and SFR page selection. The HTML simulator
shows the active page and decodes fields where the device tables supply
their names.

### Compile-time configuration

For a checked physical pinout and a diagram in the HTML listing, see
[board configuration](board.md). Use [local configuration plans](configuration.md) to compute register
settings in C. The bundled [GPIO library](gpio.md) combines pin
requests into masks. The [Timer 1 and UART0 helpers](serial.md)
search prescalers and reload values at compile time. Include
`<djnz51.h>` and use `djnz51_consteval_assert(condition);` to reject an
invalid or runtime-dependent result. Ordinary volatile writes retain their order.

## Supported subset

djnz51 implements a freestanding subset of C11 with selected C23 features
including `bool`, `true`, `false`, binary literals and [`#embed`](#embedding-binary-data).
Check [language support and headers](compatibility.md) before importing a library.

### Porting firmware

See [Porting from C51](porting-from-c51.md) for register and bit
declarations, SDK headers and assembly replacements.

* Put repeated `-I dir` and `-D NAME=value` options before the source paths.
  Project headers take precedence over the embedded headers.
* For console I/O, include `<stdio.h>` and bind the
  [device functions](#device-functions) with djnz51 attributes or select
  [blocking C2D output](#blocking-c2d-output) or [semihosting](#semihosting).
* djnz51 uses C11 rules for `f()` declarations and variadic macros. Use
  `f(void)` for a zero-argument prototype. Keep the comma after the last
  named macro argument even when the variadic part is empty, unless the
  macro uses [`__VA_OPT__`](compatibility.md).
* [Variable-length arrays](compiler.md#variable-length-arrays) reserve a
  fixed amount of RAM at link time.
* [C11 threads](threads.md) use a firmware timer and bounded stack images in on-chip XDATA.
* [C11 atomics](interrupts.md#atomics) support shared RAM between
  foreground code and interrupt handlers at any supported priority. All memory
  orders use sequential consistency.
* [Software floating point](floating-point.md) supports 24, 32 and
  48 bits. Constant initializers such as `float x = 1.0;` incur no runtime
  conversion. Include `<float24.h>` and use `(float24_t)1.0` for 24-bit arithmetic,
  or use `1.0f` for binary32.
  The compiler can [eliminate some promotions](floating-point.md#choosing-a-precision)
  to six-byte `double`. Most math functions use single precision.
  [Square root](floating-point.md#arithmetic-and-headers) also supports `double`.
* Use ordinary or `u8` strings for UTF-8 text, `L` or `u` for UTF-16 and
  `U` for UTF-32. See [character and string literals](compatibility.md#character-and-string-literals)
  for element types and array sizes.

### Data layout

Use `<stdint.h>` when the width matters. For example, `uint8_t` holds a
register byte and `uint16_t` holds a timer reload value. Keep `char` for
text and `int` for interfaces such as `getchar()` that also return `EOF`.

Objects have byte alignment. Multi-byte integers are little-endian.
Signed integers use two's complement. Executable signed addition,
subtraction, multiplication and negation wrap at the promoted result
width. See [integer semantics](compiler.md#integer-semantics) for
conversions, shifts and constant-expression diagnostics.

| Type | Bits | Target details |
| --- | ---: | --- |
| `char` | 8 | Plain `char` is unsigned. |
| `int` | 16 | |
| `ptrdiff_t` | 24 | Signed result of pointer subtraction on every target. |
| `int24_t`, `uint24_t` | 24 | Optional exact-width types in `<stdint.h>` with rank between `int` and `long`. |
| `long` | 32 | |
| `long long` | 64 | [Software arithmetic and costs](facilities.md#integer-widths) |
| `float24_t` | 24 | Alias for `__float24` in `<float24.h>`, 16 significant bits. |
| `float` | 32 | Binary32, 24 significant bits. |
| `double`, `long double` | 48 | Distinct types, 40 significant bits and the binary32 exponent range. |
| Object pointer | 16 or 24 | [Storage can shrink](compiler.md#pointer-model) without changing `sizeof`. |

For an enum without an explicit underlying type, djnz51 chooses the
smallest integer representation that holds every value, including the
24-bit integer types. It prefers unsigned for one-byte nonnegative ranges
and signed for wider ranges when either sign works. A one-byte enum
promotes to `int` in arithmetic.

Under the [C23 enum rules](https://www.open-std.org/jtc1/sc22/wg14/www/docs/n3096.pdf#page=126),
the constants have type `int` after the closing brace if every value fits
in `int`. Otherwise they have the enum type. Inside the list, an explicit
value outside the `int` range keeps its expression type. An implicit
increment can widen the preceding constant without changing signedness.

Use a fixed underlying type to keep record layouts and array strides
stable when adding members. Each constant then has the enum type and
must fit its range. A fixed declaration can precede the member list.

```c
#include <stdint.h>

enum Device : uint32_t;
enum Device : uint32_t { UART_A = 0x10001, UART_B };
static_assert(sizeof(enum Device) == 4 && UART_B == 0x10002);
```

djnz51 defines `__DJNZ51__` to 1. Under that guard, `<stdint.h>` exposes
`__int24` and `unsigned __int24` as the two 24-bit types above. Their
limit macros work in `#if` and preserve the corresponding type in C
expressions. To give a constant a 24-bit type, use a cast such as
`(uint24_t)0xabcdefUL`. Use
`PTRDIFF_MIN` and `PTRDIFF_MAX` for pointer differences. The 24-bit
result covers differences across an entire 64 KiB CODE address space.
When passing a pointer difference through `...`, retrieve it with
`va_arg(ap, ptrdiff_t)`. General
`_BitInt(N)` is unsupported.

Leave RAM placement to the compiler by default. When hardware requires a
specific memory space, use a [RAM region attribute](porting-from-c51.md#require-a-ram-region-only-when-necessary)
such as `[[djnz51::xdata]]` on the buffer declaration.

Fixed-size arrays and records can span multiple XDATA pages. Each must
fit in a single memory space. CODE arrays can span multiple flash pages. By default, djnz51 puts eligible
`const` objects with static storage duration in CODE (flash). This includes
wide integer, floating-point, struct and pointer tables. A scalar constant
can fold directly into instructions. Volatile and atomic objects stay in
RAM, as do objects with an explicit RAM constraint. See
[placement](compiler.md#placement) and
[record layout](compiler.md#record-layout).

### Embedding binary data

Use C23 `#embed` to include a binary resource directly in a C initializer.
For example, a font can stay in flash without a startup copy to RAM.

```c
#include <stdint.h>

static const uint8_t font[] = {
#embed "font.bin"
};
```

Quoted names search the source file's directory first, then the `-I`
directories. Angle names search only the `-I` directories. Use
`__has_embed` to check for optional resources. See
[resource parameters and examples](compiler.md#binary-resources).

### Inline assembly

Check the [8051 intrinsics](facilities.md#8051-intrinsics) first for
interrupt masking, bit test-and-clear, byte parity and `NOP`.

Use `__asm__("SWAP A" : "+a"(x));` to swap the nibbles of a byte.
[Inline assembly](inline-assembly.md) supports local branches,
named operands and register constraints. djnz51 handles the moves between
C values and assembly operands as it optimizes calling conventions.

### Calls and interrupts

Direct functions and [callbacks](compiler.md#callback-dispatch)
accept up to 127 named parameters. Hidden arguments for [aggregate results](compiler.md#aggregate-calls)
and [variadic calls](facilities.md#variadic-functions) have separate slots.
The practical limit depends on how many values need RAM at the same time.
The compiler can remove unused argument slots while preserving side effects.

djnz51 can turn both direct and mutual tail recursion into loops.
For other supported
[recursive calls](compiler.md#recursion), check the depth in the
map or HTML listing. It can change between builds. Set
`[[djnz51::max_depth(N)]]` on the definition to fix the limit, including
the initial call. Exceeding it traps in a loop. For deeper recursion,
[`-recursion-stack=N`](compiler.md#recursion-in-xdata) reserves N bytes
in XDATA per recursive execution context.

Use `[[djnz51::interrupt(1)]]` on the handler definition when firmware manages
Timer 0 interrupt delivery. Use `-irq 1=tick` for compiler-managed setup.
For high priority, use `[[djnz51::interrupt(1, 1)]]` and configure the
hardware accordingly, or use `-irq 1:1=tick` for automatic setup.
See [interrupts and stack bounds](interrupts.md) for nesting,
shared state and automatic register bank selection.

## Console I/O

### Choose a console

| Goal | What to supply |
| --- | --- |
| Inspect output in the [simulator](simulator.md#firmware-console) without UART setup | Build with [`-semihosting`](#semihosting) and keep the map. |
| Print through a debugger on hardware | Check [C2 support and timing costs](hardware.md#semihosted-stdout). |
| Send or receive UART bytes | Initialize the UART and provide the [device functions](#device-functions) below. |
| Print on an SB1 with a Pi or Pico and no spare UART | Reserve P2.7 for [blocking C2D output](#blocking-c2d-output). |
| Format a string in memory | Use `snprintf` with a buffer and its size. |

For output to a RAM buffer, `snprintf` needs no console driver.
It returns the byte count excluding the terminating zero, including
bytes that did not fit. On success a nonzero capacity reserves one
byte for the terminator. Use `snprintf(NULL, 0, ...)` to measure the
required length. Keep the result within the range of `int`. With
`sprintf` the caller must provide space for the entire string.

### Device functions

Include `<stdio.h>` and call `putchar`, `getchar`, `puts` and `printf` by their
standard names. For firmware-managed I/O, supply one definition per direction used across the
whole program. This example assumes a UART driver with a blocking send
and a read that returns an unsigned byte or `EOF`.

```c
#include <stdint.h>
#include <stdio.h>

void uart_send(uint8_t byte);
int uart_read(void);

[[djnz51::putchar]] static int console_write(int ch) {
    uint8_t byte = (uint8_t)ch;
    uart_send(byte);
    return byte;
}

[[djnz51::getchar]] static int console_read(void) {
    return uart_read();
}
```

Choose your own function names. The compiler reserves `putchar` and
`getchar` and directs calls to the annotated functions without generating
wrappers. Output alone (including `puts` and `printf`) needs only
`[[djnz51::putchar]]`. Both functions return the unsigned byte as an
`int`, or `EOF` on failure or end of input.

Initialize the device before use. Send explicit `\r\n` for terminals
that require both characters. See the [supported formats](compatibility.md#freestanding-headers)
and the [UART0 example](../benchmarks/threads/digits.c).

### Blocking C2D output

On EFM8SB1, `-stdout=c2d` supplies the output hook for `putchar`, `puts`
and `printf` and defines `__DJNZ51_C2D`. Omit your own output hook.
The example below for semihosting works with either provider.
`fflush(stdout)` and `fflush(NULL)` return zero because each byte goes
straight to the pin. Input still needs a separate provider.

Reserve P2.7 exclusively for C2D. The first write enables the crossbar
and selects open-drain output on P2.7. Check what enabling the crossbar
will do to your other pins. The provider preserves other XBR2 settings
and restores SFRPAGE. It leaves the pin released between bytes.

Each call busy-waits for the waveform to finish even with no host attached.
At the SB1 reset clock, allow about 22 ms per byte by default or 1.8 ms
with `-stdout=c2d -transport pico` at compile time. The Pico 2 receiver
accepts both timings. Keep the default for direct Pi GPIO capture.
Changing the flash transport cannot change the timing in a compiled
image. Account for watchdog deadlines. Interrupts remain enabled if already enabled, so a long ISR
or context switch can spoil a character. Use one writer, avoid printing
from interrupts and keep the system clock stable during a byte.
See [Pi and Pico 2 capture](hardware.md#blocking-c2d-stdout) for wiring and commands.

### Semihosting

On EFM8, `-semihosting` (also `-stdout=semihosting`) supplies the output hook for `putchar`, `puts`
and `printf`. Omit the firmware `[[djnz51::putchar]]` definition.
The compiler defines `__DJNZ51_SEMIHOSTING` so a program can select
between C2 and UART at build time. The [simulator console](simulator.md#firmware-console)
supports semihosting on EFM8 and UART0 with the bundled SB1 and BB3
plugins. Input still needs a `getchar` provider.

For the EFM8SB1, save this as `hello.c` in a new directory. The first
statement in `main` disables the watchdog. Review that choice before
using it on a board.

```c
#include <device.h>
#include <stdio.h>

void main(void) {
    PCA0MD &= (uint8_t)~PCA0MD_WDTE__BMASK;
    printf("Ready\n");
    printf("Count %d", 42);
    fflush(stdout);
    __halt();
}
```

Build and run it in the simulator. Expect `Ready` on one line, then
`Count 42` without a trailing newline.

```sh
djnz51 -target efm8sb10f8g -semihosting -o hello.hex hello.c
djnz51 sim -console hello.hex
```

The buffer flushes after a newline, when full, on `fflush(stdout)` or
`fflush(NULL)`, and on return from main. Empty flushes do nothing.
Flushes without a debugger discard pending bytes. The hook cannot report
whether a host received them. The only stream provided is stdout.

The default 32-byte buffer uses 33 bytes of upper IDATA including its
length. Set `-semihosting-buffer N` to request 1–127 payload bytes,
subject to stack and RAM placement. Unused output support needs no
mailbox. Serialize calls from multiple writers, including explicit flushes.
See [C2 capture](hardware.md#semihosted-stdout) and the
[two-thread example](threads.md#computing-e-and-π-on-two-threads).

## Runtime assertions

By default, a failed `assert(expr)` from `<assert.h>` loops at the assertion site.
Look up the stopped PC in the [listing](listing.md) to see the
expression and source location. Diagnostic text stays out of flash.
The loop leaves interrupt and watchdog settings alone.

To run board-specific code before the trap, mark one function definition
with `[[djnz51::assert_handler]]`. The function can be `static` and can live
in any source file in the build. Files using `assert` need only include `<assert.h>`.

```c
#include <stdint.h>
#include <assert.h>

void set_level(uint8_t level) {
    assert(level <= 100);
    /* Apply the level here. */
}

[[djnz51::assert_handler]]
static void indicate_fault(void) {
    /* Turn on the fault LED here. */
}
```

The handler's signature selects the information passed on failure.

| Parameters | Information |
| --- | --- |
| `void` | No metadata |
| `unsigned line` | Source line |
| `const char *file, unsigned line` | Filename and line |
| `const char *file, unsigned line, const char *expr` | Filename, line and stringified expression |

The location follows `#line` at the assertion site. Only the final filename
component is included, so files with the same name in different directories
look alike. A line above 65535 is a compile error when the handler requests
a line number. Only requested strings need flash space. Identical strings
share storage.

For example, firmware with a working `putchar` can use this handler in
place of `indicate_fault` to log a message such as
`sensor.c:300: assertion failed: level <= 100`.

```c
#include <stdio.h>

[[djnz51::assert_handler]]
static void log_fault(const char *file, unsigned line, const char *expr) {
    printf("%s:%u: assertion failed: %s\n", file, line, expr);
}
```

If the handler returns, execution enters the trap at the failed assertion.
The compiler rejects multiple annotated definitions across the program,
even when `NDEBUG` disables assertions. The usual interrupt ownership rules
apply to the handler. Recursion depth overflow always traps directly.

For a local override, define `DJNZ51_ASSERT_HANDLER` to the name of a
function before including `<assert.h>`. Declare that function before the
assertion. Only the override runs for those calls.

## Measuring flash usage

Run a diagnostic build to estimate the savings needed to fit a device.

```sh
djnz51 -target efm8sb10f2g -measure-only -o estimate main.c drivers.c
```

The summary gives the number of programmed bytes and the flash span from
address zero through the last programmed byte, including gaps. Omit
`-o estimate` for the summary alone. Use a prefix without `.hex` to write `estimate.map`
and `estimate.lst`. This mode never writes HEX and cannot be used with
`-html`.

A successful measurement can report an oversized image or a conflict
with a reserved flash range. RAM limits and the architecture's code
address range still apply. Use an ordinary build to check that the
firmware fits and to generate a flashable image.

## Build cache

djnz51 stores complete builds in `djnz51/v1` inside the current user's cache
directory. Pass all C files on every
invocation. djnz51 reruns preprocessing, so changes to macros, headers and
include search order are visible immediately. The SHA-256 key covers
the compiler executable, ordered filenames and preprocessed contents,
trial origin, interrupt bindings and the effective inlining seed.
Output paths can change freely.

### Inlining seed

For large families of similar helpers, the compiler samples which calls
to keep out of line. Trying a different sample can change flash use.
The default seed is `1`. Pass an unsigned 64-bit decimal integer, including
zero, to select another sample.

```sh
djnz51 -target efm8ub2 -inline-seed 42 -o firmware.hex main.c drivers.c
```

After a successful build the CLI remembers the override under
`djnz51/v1/inline-seeds`. The same set of absolute source paths shares the
setting across edits, input order, targets and compiler versions. A build
that uses a remembered value reports it on standard error, including on
cache hits. The map records the effective value in `InlineSeed`.

Pass `-inline-seed 1` to restore the default. Clearing the cache also
removes remembered seeds. With `DJNZ51_CACHE=off`, an explicit seed applies
to that invocation only and the compiler ignores remembered values.
To reproduce a build elsewhere, pass the seed from its map explicitly.

### Reusing build results

A hit restores the image, map and listing together. When only source lines
or same-length CODE table payloads change without changing evaluated code, djnz51
updates the listing and any affected bytes without repeating optimization.
Other edits rerun whole-program optimization. The compiler can reuse
[function bounds, candidate costs and page layouts](development/optimizer.md#build-cache)
when their inputs still match. Previous inlining choices help order the
search. A change that affects many candidates can still cost about as
much as a clean build.

The cache contains firmware, symbols, paths and listings. Keep it private.
Deleting the `v1` directory is safe. Missing, damaged or unwritable
entries fall back to normal compilation. djnz51 writes entries by atomic
rename and evicts the oldest first above 1 GiB or 256 entries. Each entry
can use up to 128 MiB. If a project's search history exceeds that limit,
the cache keeps as many complete records as fit.
