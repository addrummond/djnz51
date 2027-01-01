# C dialect and headers

djnz51 uses freestanding [C11](https://www.open-std.org/jtc1/sc22/wg14/www/docs/n1570.pdf)
as a baseline. It supports selected C23 features and target extensions.
It does not implement the full C11 or C23 standard. See
[writing firmware](firmware.md) for examples and the target data model.

* Check [available headers](#freestanding-headers) for library calls and missing hosted services.
* Check [intentional exclusions](#intentional-exclusions) and [implementation limits](#implementation-limits) before importing code.
* See [C23 constants and bit operations](#typed-constants-and-integer-operations) and [preprocessor features](#build-metadata-and-pragmas) for examples.

## Language support

| Area | Supported examples | Boundaries and diagnostics |
| --- | --- | --- |
| Preprocessing | Token pasting, variadic macros with `__VA_OPT__`, header inclusion, `__has_include`, `#warning`, `#pragma once`, `_Pragma`, macro-expanded `#line` and optional filename | `#line` adjusts diagnostics, `__FILE__` and `__LINE__`. Quoted includes still resolve relative to the physical source. |
| Tokens and strings | Octal and hex character escapes, adjacent string literals, string indexing and `__func__` | [UTF-8, UTF-16 and UTF-32 literals](#character-and-string-literals) and universal escapes. CODE tables can span multiple pages. See [binary resources](compiler.md#binary-resources) for C23 `#embed` and `__has_embed`. |
| Integer model | Mixed signedness comparisons, byte promotions and boolean conversion | See [target widths and 24-bit extensions](firmware.md#data-layout). |
| Expressions | Assignment values, comma, conditional expressions, `_Generic`, unevaluated operands and string sizes | See [signed arithmetic](compiler.md#integer-semantics) for overflow guarantees. |
| Declarations | C23 `typeof` and `typeof_unqual`, block `extern`, block-scope function prototypes with or without `extern`, static locals, tentative definitions, repeated typedefs for compatible types that are not variably modified, enums, static inline functions and [djnz51 inline functions and variables](compiler.md#header-definitions) | See [RAM placement](compiler.md#placement) for storage and lifetime constraints. |
| Records | Forward declarations, anonymous structs, multidimensional array members, arrays of records and pointers, callback members, named unions, nested anonymous unions with promoted scalar and composite members, self-referential pointer members, flexible array members, bit-fields, structure arguments and returns | For flexible arrays, djnz51 allocates only the fixed prefix. See [record layout](compiler.md#record-layout) for packing and exclusions. |
| Arrays and initialization | Fixed, inferred-bound and variable-length array typedefs, matrices, arrays of row pointers, [byte table initializers](compiler.md#character-array-initialization), repeated designators, nested replacements, struct compound literals and `int a[static 1]` | See [variable-length arrays](compiler.md#variable-length-arrays) for runtime bounds and placement limits. Static pointer initializers can refer to file-scope compound literals. |
| Object pointers | Indexing, increment, equality, signed differences in elements, `->`, `restrict`, `void *`, arrays of pointers, multilevel pointers to scalars and records with intermediate qualifiers and [explicit object pointer conversions](compiler.md#explicit-pointer-conversions) | See [pointer limits](compiler.md#pointer-model) for storage and initializer restrictions. |
| Calls | Function typedefs, typed prototypes, C11 non-prototype declarations, identifier-list definitions, [fixed and variadic callbacks](compiler.md#callback-dispatch), mutable callback matrices, indirect calls through row and slot pointers, callbacks with by-value record arguments and results, pointer and callback returns and function pointers passed through `...` | See [variadic calling conventions](facilities.md#variadic-functions). |
| Statements | Loop declarations, switch, continue, break and goto together | Invalid jump contexts, undefined labels, duplicate cases and multiple defaults are diagnosed. A loop initializer rejects static storage and RAM placement attributes regardless of specifier order. |
| Constraints | Constant assertions and byte alignment | Diagnostics cover invalid constant expressions, non-lvalues, const violations, incompatible pointers, invalid widths, declarations and return types. A bare return in an `int` function reports `expected a return value`. Falling off the end is valid when the caller discards the result. Reaching the end of `int main(void)` returns zero. |

## Intentional exclusions

djnz51 excludes digraphs and trigraphs. Complex
arithmetic is optional in C11 and djnz51 defines `__STDC_NO_COMPLEX__`.
[C11 threads](threads.md) require a slot count via `-max-threads` and a
`djnz51_tick_hz` definition in the firmware.

The dialect reserves C23 keywords such as `bool`, `true`, `false` and
`typeof`. For example, `#undef bool` removes the header macro but the
parser still rejects `int bool;`. C11 permits that identifier. The
[C11 audit](development/c11.md) describes the checks and remaining limits.

Use ordinary punctuation such as `[`, `]` and `#`. Neither the digraph
`%:` nor the trigraph `??=` starts a directive. Trigraphs remain literal
in strings, and `??/` at the end of a line does not join it to the next.

## Character and string literals

| Prefix | Character constant type | String element type | Encoding |
| --- | --- | --- | --- |
| None | `int` | `char` | UTF-8 bytes |
| `u8` | Strings only | `char` | UTF-8 bytes |
| `L` | `wchar_t` | `wchar_t` | UTF-16 |
| `u` | `char16_t` | `char16_t` | UTF-16 |
| `U` | `char32_t` | `char32_t` | UTF-32 |

Include `<stddef.h>` for `wchar_t` and `<uchar.h>` for `char16_t` and
`char32_t`. The first two types are `unsigned int` and the last is
`unsigned long`. The compiler defines `__STDC_UTF_16__` and
`__STDC_UTF_32__` to 1. The wide-character library and multibyte
conversion functions are outside the supplied headers.

```c
#include <uchar.h>

const char16_t label[] = u"A\U0001F642";
const char32_t point[] = U"\U0001F642";
_Static_assert(sizeof label == 8, "A, surrogate pair and terminator");
_Static_assert(sizeof point == 8, "one character and terminator");
```

An unprefixed string next to a prefixed one takes the same encoding.
Distinct explicit prefixes in one sequence are rejected. A universal
character name such as `\u03A9` encodes a Unicode scalar. An octal or
hexadecimal escape supplies one code unit and must fit the element width.
For example, `u"\xD83D\xDE42"` has the same contents as `u"\U0001F642"`.
Wide character constants that produce multiple units take the final
unit, including the low surrogate of a UTF-16 pair. Use `U'\U0001F642'`
to keep the full value in a single constant. These rules also apply
in `#if` and `#elif`.

A string includes one zero element at the end. An array with an explicit
bound can omit that element if the other units fill the array exactly.
An inferred bound counts code units including the terminator. `sizeof`
counts bytes. See [array initialization](compiler.md#character-array-initialization).

## Typed constants and integer operations

These C23 features are available with the default C11 version macro.

```c
#include <stdint.h>
#include <stdbit.h>
#include <stdckdint.h>

constexpr uint8_t pages = 8;
constexpr uint8_t columns = 128;
static_assert(pages * columns == 1024);

// Return the first active page, or pages if the mask is empty.
uint16_t first_page(uint8_t mask) {
    return stdc_trailing_zeros(mask);
}

bool advance(uint8_t *column, uint8_t step) {
    uint8_t next;
    if (ckd_add(&next, *column, step) || next >= columns)
        return false;
    *column = next;
    return true;
}
```

Declare one explicitly typed object per `constexpr` definition. Its initializer
must be constant and implicit conversions must preserve the value. The object
is read-only and has internal linkage at file scope. Integer constants and
direct integer members of named constant structs work in array bounds, enum
values and static assertions. A local scalar needs storage only when its
address is taken.

Supported objects include arithmetic scalars, fixed arrays and braced structs
with ordinary arithmetic members. Array indexing remains an ordinary load.
Pointer constants, unions, bit-fields, volatile and atomic objects, and
`auto` type inference are outside this subset.

The generic `stdc_*` operations use the width of their unsigned argument.
For example, `stdc_trailing_zeros((uint8_t)0)` returns 8. Integer promotions
can change the type of an expression, so cast a complemented byte back to
`uint8_t` before passing it to a generic operation.

`ckd_add`, `ckd_sub` and `ckd_mul` evaluate each argument once and return
true if the mathematical result is outside the destination type's range.
They store the low bits even on overflow. Use a temporary like `next` above
to keep the original value on failure. Operands can differ in width and
signedness. Direct byte operations can use the 8051 carry and overflow flags.
Wide multiplication checks can require software division.

## Build metadata and pragmas

`__DATE__` and `__TIME__` expand to string literals such as `"Jan  1 1970"`
and `"00:00:00"`. Each translation unit uses one local timestamp, including
its headers. For reproducible builds set `SOURCE_DATE_EPOCH` to a nonnegative
Unix timestamp in seconds. The compiler then formats both macros in UTC.

The C23 extensions below are available with the C11 version macro.

Apostrophes can separate digits in numeric literals such as `1'000`,
`0b1010'0011`, `0xFF'00u` and `3.14'15`. Integer separators work in
`#if` and `#elif`. Macro stringification preserves the apostrophes.

When `true` or `false` remains after macro expansion in an active `#if`
or `#elif`, djnz51 warns once per condition and uses the C23 values 1 and 0.
C11 treats both identifiers as 0 without macro definitions. Use `1` and
`0` directly or include `<stdbool.h>` before the condition. A test such
as `defined(true)` only checks whether a macro exists.

* In `#if` and `#elif`, `__has_include("config.h")` and
  `__has_include(<stdint.h>)` use the same search as `#include`. A probe
  checks availability without preprocessing the header.
* In a variadic macro, `__VA_OPT__(tokens)` contributes its contents only
  when the expanded variadic argument contains tokens. For example,
  `#define LOG(fmt, ...) log_msg(fmt __VA_OPT__(,) __VA_ARGS__)` accepts
  both `LOG("ready")` and `LOG("code %d", code)`. For macros with named
  parameters that omit `__VA_OPT__` from the replacement list, supply the
  separating comma even when the variadic argument is empty.
* An active `#warning` writes its message and presumed source location to
  standard error and allows compilation to continue.

Function-like macros can span ordinary lines, including the gap before
the opening parenthesis. Macro redefinitions must preserve the parameter
names, replacement tokens and whitespace separation between tokens.
Use `#undef` before replacing a user macro with a different definition.

Use `_Pragma` to generate a pragma from a macro, for example
`#define PRAGMA(x) _Pragma(#x)`. Both spellings recognize `once` and the
standard floating-point switches. The target always uses a fixed floating
environment and performs no implicit contraction. Unknown pragmas are ignored.

## Implementation limits

* Preprocessor expressions use signed and unsigned 64-bit arithmetic.
  Ordinary multicharacter constants pack bytes in source order, keeping
  the last two as a signed 16-bit `int`. This also applies in `#if` and
  `#elif`. The preprocessor allows `##` to form operators as well as
  identifiers and numbers.
* Identifiers can contain UTF-8 characters and universal character names
  from C11 Annex D. For example, `\u03B1` and `α` identify the same
  object or macro. Combining marks cannot start an identifier.
* [Recursion](compiler.md#recursion) supports direct, mutual and resolved
  callback cycles. Choose automatic bounds, explicit depth limits or
  a shared XDATA budget per execution context. Storage is finite.
* Up to 127 named parameters are accepted. Register and RAM pressure
  can make a particular call impossible on the target.
* Types have byte alignment. `_Alignas` accepts zero, one or a supported
  type. [Explicit XDATA objects](porting-from-c51.md#require-a-ram-region-only-when-necessary)
  also accept power-of-two alignment up to 65536. `offsetof` supports
  nested members and constant array indices such as
  `offsetof(struct Packet, rows[1].data[2])`. A bit-field has no byte
  offset of its own.
* [Signed wrapping](compiler.md#integer-semantics) extends C11 for executable
  addition, subtraction, multiplication and negation.
* djnz51 diagnoses division or remainder by zero and signed minimum divided
  by −1 in integer constant expressions. It emits no runtime checks.
* `inline` affects [linkage](compiler.md#header-definitions). djnz51 warns about
  [inline extensions](compiler.md#c11-portability) and retains their behavior.
  The compiler decides which calls to inline. It can [reuse loads through restricted
  pointer parameters](development/optimizer.md#load-reuse-with-restrict).
  Use `restrict` only when the caller satisfies its aliasing requirements.

## Freestanding headers

For header selection djnz51 defines `__STDC__` as 1, `__STDC_VERSION__` as
`201112L`, and `__STDC_HOSTED__` as 0. Test `__DJNZ51__` for target-specific
code. The version macro identifies the compatibility baseline. Check the
individual features above before importing code that relies on full C11.

The [embedded headers](../internal/cpp/include) are selected after project
headers. The table also lists optional facilities for firmware, including
the subset of `<stdio.h>`. Public functions defined in these headers use
[shared inline definitions](compiler.md#header-definitions).

| Header | Facilities and limits |
| --- | --- |
| `<assert.h>` | [Runtime assertions](firmware.md#runtime-assertions) trap locally with an optional firmware handler. Diagnostics appear in the listing. There is no standard error stream or hosted `abort()`. Re-including the header respects the current `NDEBUG` definition. |
| `<threads.h>`, `<djnz51/threads.h>`, `<time.h>` | [Bounded threads, timer hook and firmware calendar clock](threads.md). |
| `<limits.h>` | Integer ranges and width macros, including `CHAR_BIT` (8) and `INT_WIDTH` (16). |
| `<stdint.h>` | Exact, least and fast types use the corresponding 8/16/32/64-bit widths. The header also provides the optional exact-width types `int24_t` and `uint24_t` and their limits. Constant macros follow integer promotions, including `int` for `UINT8_C`. |
| `<stdbit.h>` | Endianness macros, all 14 generic bit operations and typed functions with suffixes `_uc`, `_us`, `_ui`, `_ul`, `_ull` and the target extension `_u24`. |
| `<stdckdint.h>` | [Checked arithmetic](#typed-constants-and-integer-operations) on signed and unsigned integers, including 24-bit types. Plain `char`, Boolean and enumerated types are excluded. |
| `<stddef.h>` | 16-bit `size_t`, signed 24-bit `ptrdiff_t`, `NULL` and member `offsetof` are provided. `max_align_t` has byte alignment and `wchar_t` is unsigned 16-bit. |
| `<string.h>` | `memcpy`, `memmove`, `memset`, `memcmp`, `memchr`, `strlen`, `strcpy`, `strncpy`, `strcat`, `strncat`, `strcmp`, `strncmp`, `strchr`, `strrchr`, `strspn`, `strcspn`, `strpbrk` and `strstr`. Sources can live in RAM or CODE. Use `memmove` for overlapping ranges. |
| `<stdlib.h>` | Integer arithmetic (`abs`, `labs`, `llabs`, `div`, `ldiv`, `lldiv`) and decimal conversion (`atoi`, `atol`, `atoll`). Input values and results must fit the destination type. `rand` and `srand` share a deterministic stream across translation units, with default seed 1 and `RAND_MAX` 32767. No heap or hosted process services. |
| `<uchar.h>` | `char16_t` and `char32_t` only. |
| `<stdarg.h>` | See [argument types, limits and cursor semantics](facilities.md#variadic-functions). |
| `<stdio.h>` | Firmware binds [console I/O](firmware.md#console-io) with `[[djnz51::putchar]]` and/or `[[djnz51::getchar]]`. `puts` appends a newline. `printf` and `vprintf` support `%%`, `%c`, `%s` and integer conversions `d i u o x X` with optional `l`. They return the byte count (must fit in `int`) or `EOF` on output failure or unsupported format. [Floating-point conversions and precision](floating-point.md#formatted-output) are available automatically. [Semihosting](firmware.md#semihosting) and [blocking C2D](firmware.md#blocking-c2d-output) supply the output hook, stdout and fflush. The same conversions work in `sprintf`, `snprintf`, `vsprintf` and `vsnprintf` without a console hook. Supports `-`, `0`, literal width and precision up to 255. No file I/O. |
| `<stdatomic.h>` | [Atomic operations](interrupts.md#atomics) on RAM at all supported interrupt priorities. |
| `<stdbool.h>` | `bool` expands to `_Bool`. The constants `true` and `false` expand to `1` and `0` with type `int`. |
| `<iso646.h>`, `<stdalign.h>`, `<stdnoreturn.h>` | Alternative operator spellings, alignment and `noreturn`. Types have byte alignment. |
| `<float.h>`, `<fenv.h>` | [32- and 48-bit limits](floating-point.md), fixed rounding direction, no exception flags. |
| `<float24.h>` | Includes `<float.h>` and adds [`float24_t` and `FLT24_*` limits](floating-point.md). |
| `<math.h>`, `<tgmath.h>` | Real single-precision functions, double-precision `sqrt` and generic dispatch. See [costs and limitations](floating-point.md#arithmetic-and-headers). |

Include `<device.h>` for the selected EFM8 family’s [peripheral bindings](peripherals.md).
