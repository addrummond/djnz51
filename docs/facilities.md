# Integer widths, variadic calls and byte transfers

This guide compares flash and RAM costs for integer widths, variadic
calls and byte transfers. See the [floating-point guide](floating-point.md)
for measured costs of 24-, 32- and 48-bit arithmetic.

## 8051 intrinsics

The built-in [`__halt()`](simulator.md#program-completion) needs no header.
It marks a non-returning self-jump as the end of a simulation.

Include `<djnz51.h>` to use these operations. Call them directly in C.
They have no function addresses.

| Call | Effect |
| --- | --- |
| `djnz51_nop()` | Emit one `NOP`. Use a hardware timer for elapsed time. |
| `djnz51_parity(x)` | Return `true` if the low byte of integer `x` has an odd number of set bits. Evaluates `x` once. |
| `djnz51_irq_save()` | Return the previous global interrupt enable (EA) as a `bool` and clear EA in one `JBC`. |
| `djnz51_irq_restore(saved)` | Restore EA from the saved value. Individual interrupt enables are unchanged. |
| `djnz51_test_and_clear(flag)` | Return the previous bit as a `bool` and clear it with a single `JBC`. Pass the flag itself. |

For example, if an interrupt handler sets `pending`, the foreground
can consume the request without a separate read and write.

```c
#include <djnz51.h>

volatile bool pending;

bool take_request(void) {
    return djnz51_test_and_clear(pending);
}
```

The compiler reserves bit RAM for the flag. Use a writable, non-atomic
`volatile bool` at file scope or a block-scope `static volatile bool`.
Taking its address or assigning it to a byte-addressed region prevents
bit placement. Multiple requests before the next check coalesce.

A writable [peripheral bit](porting-from-c51.md#bind-peripherals)
declared with `[[djnz51::sbit]]` also works, except on PSW, ACC and B.
Check the device's register semantics first. `JBC` is a read-modify-write
instruction and reads a port's output latch. Use it only where clearing
the bit this way is appropriate.

See [critical sections](interrupts.md#critical-sections) for an example
that protects more than one access.

## Integer widths

Check input bounds before widening a calculation. For example, six
measurements each bounded by `UINT32_MAX / 6` fit in a `uint32_t` sum.
For a rounded percentage, `spread * 100 + average / 2` fits in 32 bits
when both unsigned 32-bit inputs are at most `UINT32_MAX / 101`.
Handle a zero average before dividing.

Signed and unsigned `long long` occupy eight little-endian bytes.
The default return convention uses the entire R0–R7 bank. Incoming
64-bit arguments use frame storage. The compiler implements arithmetic
in software and diagnoses signed overflow in constant expressions.

To compare integer widths, save this as `add.c`. Change the typedef
to `uint8_t`, `uint16_t`, `uint24_t` or `uint64_t` for other rows.

```c
#include <stdint.h>
typedef uint32_t T;
volatile T a, b, out;
void main(void) { out = a + b; }
```

```sh
djnz51 -target classic -measure-only -o add add.c
```

Read the programmed byte count and add `RAM` and `Stack` in `add.map`
for these examples. The totals include startup and a two-byte stack
bound. For programs using upper IDATA or XDATA, inspect each region in
the [memory map](listing.md#memory-map) separately.

| Width in bits | Flash bytes | RAM bytes including stack |
| ---: | ---: | ---: |
| 8 | 23 | 13 |
| 16 | 35 | 16 |
| 24 | 44 | 19 |
| 32 | 53 | 26 |
| 64 | 104 | 58 |

## Variadic functions

For `printf` formats, see [`<stdio.h>`](compatibility.md#freestanding-headers)
and [floating-point output](floating-point.md#formatted-output).
To write your own variadic function, include `<stdarg.h>`. Both
`va_start(ap, last)` and `va_start(ap)` are available. An ellipsis can be the only parameter. Passing
a `va_list` by value copies its position. A helper taking `va_list *p`
can advance the original with `va_arg(*p, int)`. A writable `va_list`
member or array element works too, as in `va_arg(state.ap, int)`.

The caller packs unnamed arguments into an automatic object, in source
order, without alignment gaps. One hidden object pointer points to
this block. A call with no unnamed arguments passes zero and allocates
no block. The ordinary frame analysis protects the block across nested
calls. Each call site can reserve space in its caller's frame. Check the
map for the actual RAM cost. A variadic function can have 127 named
parameters. The argument block and aggregate return address each use a
separate hidden slot.

* Byte integers and booleans promote to 16-bit `int`. Wider integers
  retain their types, including the three-byte `uint24_t` type.
* `__float24` and `float` promote to six-byte `double`. Read them with
  `va_arg(ap, double)`. Use `va_arg(ap, long double)` for `long double`.
* Object pointers use full [target addresses](compiler.md#address-encoding-and-limits). Supported arguments
  include strings, array names, stored pointers and address expressions.
  Read a pointer into a matching typed pointer variable.
* A named struct or union value passes through a private copy. Retrieve
  it into an aggregate of the same type.
* Function pointers occupy two bytes on all targets. Retrieve them
  with a matching function pointer type. The compiler considers the
  compatible targets passed through all reachable variadic calls,
  including calls that forward a copied `va_list`.
* The argument block is limited to 256 bytes and must fit the caller's
  frame. It carries no type tags or runtime bounds. A type mismatch or
  reading beyond the supplied arguments can read unrelated memory.

When partial evaluation can match a `va_arg` read to a call, the compiler
can warn about missing arguments and incompatible types. For example,
`printf("%ld", 42)` passes an `int` where the library reads a `long`.
Use `42L` or change the conversion to `%d`. The same check applies to
your own variadic functions. Runtime format strings, unresolved branches
and evaluation limits can prevent a diagnosis.

For a two-input sum of volatile unsigned 16-bit globals with a volatile
result, a fixed two-parameter helper used 35 bytes of flash and 16 bytes
of RAM including stack on `classic`. A count-driven loop using
`va_arg(ap, unsigned)` used 132 and 34 bytes respectively. This comparison
includes the loop. Measure your own calls together because the compiler
can inline or specialize them.

### Forwarding arguments to a callback

A variadic callback uses the same calling convention as a direct call.
For example, this callback accepts another function pointer through
`...` and calls it with an integer.

```c
#include <stdarg.h>

typedef int (*Op)(int);
typedef int (*Apply)(int, ...);

int apply(int value, ...) {
    va_list ap;
    va_start(ap, value);
    Op fn = va_arg(ap, Op);
    va_end(ap);
    return fn(value);
}

int inc(int x) { return x + 1; }
Apply run = apply;
int example(void) { return run(41, inc); }
```

To forward an existing list, give the receiving callback a `va_list`
parameter and consume the arguments before the wrapper returns.
Here each unnamed argument has type `int`.

```c
#include <stdint.h>
#include <stdarg.h>

typedef int (*Reducer)(uint16_t count, va_list args);

int sum(uint16_t count, va_list args) {
    int total = 0;
    while (count--)
        total += va_arg(args, int);
    return total;
}

int reduce(Reducer fn, uint16_t count, ...) {
    va_list args;
    va_start(args, count);
    int result = fn(count, args);
    va_end(args);
    return result;
}

int example(void) {
    return reduce(sum, 3, 4, 5, 6);
}
```

## Library operations

The following measurements use a 16-byte transfer in a simulator
mailbox loop. Each entry gives the complete image size in bytes and
the RAM bound including stack. The indexed loop has a byte counter.
Both helpers take a 16-bit count. The typed helper takes byte pointers
and the generic helper converts `void *` arguments to byte pointers.

| Operation | Indexed loop | Typed helper | Generic helper |
| --- | ---: | ---: | ---: |
| Copy | 61 / 47 | 97 / 50 | 154 / 60 |
| Fill | 46 / 30 | 80 / 37 | 103 / 42 |

Reproduce the [six transfer cases](../internal/mcs51/facilities_test.go)
with `go test -count=1 -v -run '^TestByteTransferCosts$' ./internal/mcs51`.
The helpers return no value. The totals include loop and call overhead.
For shared helpers, measure the complete image with all call sites.
