# Floating point on the 8051

Use `float` for binary32. Use `__float24` or the equivalent `float24_t`
from `<float24.h>` to save flash, RAM and cycles when four reliable decimal
digits are sufficient. Use `double` for 11 reliable decimal digits.
All three formats have an eight-bit exponent and little-endian storage.

| Property | `__float24` | `float` | `double` and `long double` |
| --- | ---: | ---: | ---: |
| Object size | 3 bytes | 4 bytes | 6 bytes |
| Significand including the implicit bit | 16 bits | 24 bits | 40 bits |
| Gap above 1 | 2⁻¹⁵ | 2⁻²³ | 2⁻³⁹ |
| Smallest positive normal | 2⁻¹²⁶ | 2⁻¹²⁶ | 2⁻¹²⁶ |
| Smallest positive subnormal | 2⁻¹⁴¹ | 2⁻¹⁴⁹ | 2⁻¹⁶⁵ |
| Decimal constant expression | `(float24_t)0.125` | `0.125f` | `0.125`, `0.125L` |
| Hexadecimal constant expression | `(float24_t)0x1p-3` | `0x1p-3f` | `0x1p-3`, `0x1p-3L` |

`double` and `long double` are distinct C types with the same representation.
The six-byte format stores one sign bit, an exponent biased by 127 and
39 fraction bits. Widening a finite binary32 value appends 16 zero
fraction bits. Convert explicitly when exchanging data with a system that
uses IEEE binary64. The extra precision does not extend the maximum
exponent.

## Choosing a precision

```c
#include <stdint.h>
#include <float24.h>

float24_t update(float24_t previous, uint16_t sample) {
    return previous + (float24_t)0.1 * (sample - previous);
}
```

Arithmetic with an integer and a floating operand uses the floating
operand's format. Mixed floating operands use the higher rank, in the
order `__float24`, `float`, `double`, `long double`.
The cast in the example rounds `0.1` to 24 bits at compile time, so the
multiplication and addition both use 24-bit arithmetic. Without the cast,
`0.1` promotes those operations to `double` and `0.1f` promotes them to
`float`. The integer expression `1/3` still evaluates to zero.

The compiler rounds the literal to its own type before applying the cast.
For example, `(float24_t)0x1.00010001p0` rounds up to `0x1.0002p0`.
With an `f` suffix, `(float24_t)0x1.00010001p0f` rounds to 1 because
the binary32 literal lands exactly on the midpoint.

The compiler folds constant conversions such as `float x = 1.0;` at compile
time. It also eliminates promotions when it can prove the same rounded
result. For example, given `float x`, both `x *= 1.5` and `x /= 10.0` can
use binary32 arithmetic. For `__float24 x`, even `x += 1.0` can use the
three-byte adder.

For binary32, `x += 1.0` can differ from `x += 1.0f`. At
`x = 0x1.000002p-24f`, the six-byte addition rounds to a midpoint between
two binary32 values. Converting that midpoint to binary32 gives 1, while
adding directly in binary32 gives the next value above 1.

Comparisons can use narrow arithmetic even for an inexact threshold.
For example, no binary32 value equals the six-byte constant `0.1`.
The compiler can fold `x == 0.1` to false while preserving side effects
and volatile reads. Writing `x == 0.1f` changes the comparison.

Default argument promotions convert `float` and `__float24` to `double` in
variadic and unprototyped calls. Retrieve either with `va_arg(ap, double)`.
An argument of type `long double` retains its type.

## Measured cost

Complete images for `-target classic`, including startup, with no debugger
or simulator code in flash. The RAM column is the map's direct RAM high
water mark, including the register bank. Stack is the separate maximum
stack estimate. Check the map for indirect or external storage too.

| Workload | Format | Flash bytes | RAM | Stack |
| --- | --- | ---: | ---: | ---: |
| [ADC temperature](../benchmarks/temperature.c) | 24 | 585 | 48 | 12 |
| ADC temperature | 32 | 730 | 65 | 12 |
| ADC temperature | 48 | 971 | 87 | 12 |
| [Low-pass filter](../benchmarks/filter.c) | 24 | 621 | 52 | 10 |
| Low-pass filter | 32 | 794 | 72 | 10 |
| Low-pass filter | 48 | 1,092 | 98 | 10 |
| `y = sqrtf(x)` with volatile globals | 32 | 388 | 50 | 6 |
| `y = sinf(x)` with volatile globals | 32 | 2,333 | 128 | 16 |

The temperature example models a 10-bit ADC with a 3.3 V reference and a
sensor with a 500 mV offset and 10 mV/°C slope. The simulator injects
each of the 1,024 readings after startup. With 24-bit arithmetic the
maximum absolute rounding error against the exact formula is 1/256 °C.
The 32-bit and 48-bit calculations are exact for these inputs. This measures arithmetic
error alone. The sensor and ADC introduce their own uncertainty.

From entry to `main` through its return the 24-bit build takes 194–1,134
classic machine cycles, the 32-bit build 226–2,337 and the 48-bit
build 324–4,498. These are data-dependent
costs. For high-rate interrupt handlers, measure worst-case latency and
consider moving arithmetic to foreground code.

```sh
djnz51 -target classic -measure-only benchmarks/temperature.c
djnz51 -target classic -html -o temperature.hex benchmarks/temperature.c
```

Both examples use `typedef __float24 real;`. Substitute `float` or
`double` in a copy to measure the other rows. To reproduce all six sizes
and the temperature cycle ranges, run the [simulator test](../internal/mcs51/float_test.go)
from the repository root with Go.

```sh
go test -count=1 -v -run '^TestFloatTemperature$' ./internal/mcs51
```

Whole-program specialization and code sharing mean the cost of adding
an operation can differ from its standalone size.
The [binary32 arithmetic benchmark](../benchmarks/float/arithmetic.c)
links all four arithmetic operations and a `uint32_t` conversion.
With `-target efm8bb31f64g -speed=0` it uses 1,025 bytes of flash,
77 bytes of direct RAM and an estimated 10 bytes of stack.

## Formatted output

`printf` and `vprintf` accept floating-point conversions directly. Bind
[console output](firmware.md#console-io) with `[[djnz51::putchar]]` or
use [semihosting](firmware.md#semihosting).

```c
#include <stdio.h>

void report(float celsius) {
    printf("%.2f C\n", celsius);
}
```

Use `%f` for fixed decimal, `%e` for scientific notation, `%g` for a
compact decimal representation or `%a` for hexadecimal. Uppercase forms
are available. Arguments of type `float` and `__float24` promote to
`double`. Use `L` for `long double`. The optional lowercase `l` has no
effect on floating conversions.

Decimal formats default to six digits after the point for `%f` and `%e`,
or six significant digits for `%g`. The default `%a` represents the value
exactly. A literal precision from 0 through 255 selects the number of
digits, with ties rounded to even. Field widths up to 255, left
justification (`-`) and zero padding (`0`) are supported. Dynamic
width and precision (`*`) are unsupported. An unsupported conversion
returns `EOF` after any preceding bytes have been written.

The compiler can evaluate a constant format string at compile time and
discard unused conversions. A literal containing only text and simple
`%f` conversions, such as `"%.3f V"`, uses a smaller decimal formatter.
For these `printf` calls the compiler encodes each precision in one byte.
The formatter converts the promoted value to exact decimal digits and
rounds only at output.

Even with a runtime format, if no call passes
a floating-point value through `...`, the compiler drops the floating-point
formatter and its 129-byte XDATA digit buffer. The parser can still check
precision and length modifiers. Passing a floating-point argument through
another variadic function can prevent this whole-program optimization.

To switch between output modes at compile time, prefer a variadic macro
over a variadic wrapper function. For example, `#define LOG(...) printf(__VA_ARGS__)`
lets the compiler see the format and arguments directly at each `printf` call.

Conversion time depends on the value. Keep formatting out of time-critical
handlers.

The following complete images target `efm8lb11f16e` (16 KiB flash).
The output hook stores each byte in a volatile `uint8_t` and returns
the input character. UART initialization and transmission are application costs.

| Program | Flash bytes | Direct RAM | Stack | Upper IDATA | XDATA |
| --- | ---: | ---: | ---: | ---: | ---: |
| Volatile integer, `printf("reading=%d\n", reading)` | 370 | 32 | 12 | 0 | 0 |
| Volatile double, `printf("reading=%f\n", reading)` | 1,043 | 66 | 14 | 0 | 129 |
| [Temperature](../benchmarks/temperature.c) using `float`, no output | 730 | 65 | 12 | 0 | 0 |
| Same temperature calculation with `printf("%.2f C\n", celsius)` | 1,760 | 85 | 14 | 0 | 129 |

The first two examples store the return value in a volatile `int`.
The last prints the volatile result immediately after computing it.
Direct RAM includes the register bank. Stack is the compiler estimate.
Check the linked image and map for your program.

## Arithmetic and headers

The compiler folds constant expressions and lowers runtime operations to
[integer routines](../internal/ir/runtime/softfloat.h) compiled with the
program. Only reachable routines enter the image. Foreground and
interrupt roots use independent arithmetic frames. Ordinary C functions,
including header functions, still obey the [interrupt sharing rules](interrupts.md).

* Addition, subtraction, multiplication, division, comparisons, conversion
  and negation support signed zero, gradual underflow, infinities and NaNs.
  Arithmetic rounds to nearest, ties to even. Floating-to-integer conversion
  truncates toward zero. Keep the result in range. NaN payload propagation
  and signaling NaNs are outside the supported model.
* `<float.h>` defines `FLT_*`, `DBL_*` and `LDBL_*` limits. The djnz51 header
  `<float24.h>` includes `<float.h>` and adds `float24_t` and `FLT24_*` limits.
* `<fenv.h>` provides one fixed environment with no status flags or traps. There is no implicit
  multiply-add contraction. Use `fmaf` to request a single rounding.
* [`<math.h>`](../internal/cpp/include/math.h) supplies real single-precision
  functions such as `sqrtf`, `sinf`, `atan2f`, `logf`, `powf`, `frexpf` and
  `nextafterf`, classification and comparison macros. Functions are defined
  in the header. `sqrt` computes a 48-bit double result with a 40-bit
  significand. Large combinations can exhaust direct RAM or flash.
  Transcendental functions use approximations. The simulator tests sample
  their accuracy, with no universal error bound or correct-rounding claim.
  Check exceptional results explicitly. There is no `errno` or exception
  reporting and `math_errhandling` is zero.
* [`<tgmath.h>`](../internal/cpp/include/tgmath.h) dispatches real functions
  such as `sin(x)` by the arithmetic type of the floating arguments.
  Integer-only calls use binary32 except for `sqrt`, which uses double.
  For 24-bit results the library generally computes in binary32 and
  narrows once. `nextafter` steps in the selected format. Using the generic spelling can therefore pull in binary32 code.
  Only `sqrt` accepts `double` and `long double` operands in generic math calls.
  Use an explicit conversion such as `sin((float)x)` if single precision
  suffices. Classification and comparison macros support all widths.
* This is a freestanding target. Hosted I/O, string conversion libraries,
  complex numbers and most double-precision library functions are outside
  this implementation. It does not claim full ISO C11 or Annex F conformance.
