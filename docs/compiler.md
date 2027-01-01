# Data layout, pointers and calls

For a new project, start with [type widths](firmware.md#data-layout).
Use the [memory map](listing.md#memory-map) alongside this reference.
For example, `sizeof(void *)` is two bytes on an SB1, but a cursor into
one array can occupy a single byte in the map. The [pointer model](#pointer-model)
explains why.

* [Signed arithmetic and conversions](#integer-semantics)
* [Records](#record-layout), [aggregate calls](#aggregate-calls) and [variable-length arrays](#variable-length-arrays)
* [Object pointers](#pointer-model), [address encoding](#address-encoding-and-limits) and [conversions](#explicit-pointer-conversions)
* [RAM placement](#placement), [automatic lifetimes](#automatic-storage-and-lifetimes) and [fixed flash addresses](#externally-programmed-code)
* [Character arrays](#character-array-initialization) and [binary resources](#binary-resources)
* [Header definitions](#header-definitions) and [callbacks](#callback-dispatch)
* [Recursion limits](#recursion) and [XDATA stack budgets](#recursion-in-xdata)

## Integer semantics

djnz51 guarantees that signed addition, subtraction, multiplication
and negation wrap at the result width in executable code. This extension
also applies during constant folding and partial evaluation. In a
required integer constant expression, such as an enumerator or a static
assertion, signed overflow is a compile-time error.

The guarantee excludes invalid shifts, left shifts of negative values,
unrepresentable signed left shifts, division or remainder by zero, and
division or remainder of the signed minimum by −1.

Conversions to signed types keep the low bits and interpret them in
two's complement. For example, `(int16_t)0xffffU` is −1. Right shifts
of negative signed values fill with the sign bit.

## Record layout

Struct bit-fields start at the low bit of a byte. A group can grow to
two bytes. A full byte, a field that would exceed 16 bits, an unnamed
zero-width field or an ordinary member ends the group. Plain `int`
bit-fields are signed. Supported bases are `_Bool`, `char` and `int`,
including signed and unsigned variants where applicable.

A shared storage unit inherits volatility from any of its fields.
Updating a bit-field can require a non-atomic read-modify-write sequence.

Types have byte alignment. A record with an indexed member or
overlapping composite views needs a contiguous allocation. A record
can span multiple XDATA or CODE pages, but it must fit in one memory
space. For a flexible array member, djnz51 reserves only the fixed
prefix.

Check [type widths](firmware.md#data-layout) before sharing a record
layout between devices. An object pointer takes two bytes on an SB1
and three on a BB31F64G, even if the compiler could store the same
pointer in one byte as a standalone variable.

## Aggregate calls

A by-value struct or union uses one object pointer slot. The callee
copies the object into its frame. If more arguments follow, the caller
also snapshots the value before evaluating them.

For a struct or union return, the caller passes the destination as a
hidden final argument, separate from the 127 named parameters. Each
call expression needs its own result object. In `join(next(a), next(b))`
both results occupy RAM at once. Check frame sizes in the
[memory map](listing.md#memory-map).

A struct copy moves each physical field once, including the backing
unit of a bit-field group. A scalarized union copy uses the widest
member. Records with arrays or overlapping composite views copy the
underlying bytes.

## Variable-length arrays

djnz51 reserves a fixed maximum for each variable-length array in the
RAM map. The array length doesn't change the hardware stack size.
An unconstrained array can reserve all general-purpose XDATA, so two
large arrays can fail placement even if typical lengths are small.

Give the compiler a bound it can prove. Here the mask limits `n` to
1 through 8, so the two rows need at most 16 bytes.

```c
#include <stdint.h>

uint8_t last(uint8_t n, uint8_t a[2][n]) {
    return a[1][n - 1];
}

uint8_t example(uint8_t input) {
    uint8_t n = (input & 7) + 1;
    uint8_t a[2][n];
    a[1][n - 1] = input;
    return last(n, a);
}
```

Check the reservation in the [memory map](listing.md#memory-map),
especially on parts without XDATA. The runtime limit per array is the
larger of 256 bytes and the target's allocatable XDATA size. A
nonpositive dimension or an excessive total size traps at the
declaration, even with `NDEBUG`. The check doesn't cover individual
subscripts.

## Pointer model

The compiler tracks each pointer parameter separately across the call
graph. For a known array base it can pass just the displacement. Calls at different
offsets share code, while distinct known bases can produce specialized
copies. Direct struct pointer parameters can specialize on static objects.
Static objects retain their identities across copies.

When a loop reads bytes through a parameter and the address does not
escape, the compiler can group several string literals in one CODE table.
For groups up to 255 bytes including terminators, callers can pass a
one-byte offset. The compiler keeps separate readers when it estimates
that expanding all the loops costs fewer bytes than one shared loop.
Larger groups can share a reader by passing a full address. The compiler
chooses the representation before optimizing the linked image.

For full pointer arguments, the compiler tracks which memory spaces
can reach the reader through calls and copies. If every source is in
CODE, the reader can use a 16-bit address and `MOVC` directly. Mixed
or unknown sources retain the necessary memory-space checks.

If any caller supplies a runtime address, all calls to that function use
a full address for that parameter. Forwarding the address through
other functions propagates this requirement. Other parameters remain
eligible for specialization. A `void *` always uses a full address.
The target determines `sizeof(void *)` and the size of every object pointer,
including array elements and record members. These sizes are independent
of the calling convention.

### Compact storage

For standalone pointer variables the compiler compares the linked image
with a second build using compact storage when eligible. The map's
`PointerBytes` entries report the selected physical widths. A fixed
object address can require zero storage bytes. A cursor into internal
RAM (DATA and IDATA) or into XDATA can use one byte if all assignments
stay within one page, including a page above address 255. On a
three-byte target a cursor spanning several XDATA pages or accessing a
large CODE table can use two bytes. A pointer into a single CODE table of at
most 256 bytes can store a one-byte offset. The compiler checks the final
placement again because smaller slots can change where objects fit.

This optimization preserves `sizeof` and aggregate layouts. It excludes
pointer slots whose own address is taken and pointers whose values are
compared, tested for null, copied to other slots or passed to callees.
Pointers shared with an interrupt handler retain their observable reads
and writes. The compiler keeps the ordinary representation if the
compact build would increase flash usage.

### Address encoding and limits

| Target | Object pointer bytes | Internal RAM base | XDATA base | CODE base |
| --- | ---: | ---: | ---: | ---: |
| SB1 and classic | 2 | `0xff00` | `0xfe00` | `0` |
| UB1, UB2 and LB1 up to 32 KiB flash | 2 | `0xff00` | `0x8000` | `0` |
| BB31F64G and LB12F64E | 3 | `0xff0000` | `0xfe0000` | `0` |

Add the byte offset to the base. The 32 KiB profiles use bit 15 to
distinguish RAM from CODE. Larger profiles define `__DJNZ51_FAR_POINTERS__`
and store the tag after the two little-endian address bytes. For example,
XDATA byte 0x123 has representation `23 81` on UB2 and `23 01 fe` on
LB12F64E. Avoid embedding raw pointers in persistent or wire formats.

Zero is the null pointer. Indirect access selects the memory region once
and reads or writes consecutive bytes in little-endian order. There are
no runtime type or bounds checks. Fixed-size arrays, structures and
unions may span pages, but each object must fit in one memory space.
On two-byte targets, a pointer just past the end of internal RAM can
wrap to zero.

The linker resolves static pointer initializers using final RAM and
flash addresses. Startup initializes pointer slots in RAM before
enabling interrupts. A file-local const pointer to one object can
be a fixed alias.

### Explicit pointer conversions

When the compiler can trace a pointer to a declared arithmetic object,
it can warn about incompatible reads and writes. For example, given
`int x;`, reading `*(long *)&x` triggers a warning. You can keep the converted
pointer and cast it back to `int *` before use. Reading the object's
representation through `unsigned char *` is also valid. This check is
best effort and does not cover arbitrary offsets or aggregate members.

`uintptr_t` and `intptr_t` in `<stdint.h>` match the target's object
pointer width. Casting to `uintptr_t` gives the full encoded address
even if the compiler stores only an offset.

On an SB1, the high byte selects the memory space.

| Address | What a byte pointer reads |
| --- | --- |
| `0xff80` | IDATA at offset `0x80` |
| `0xfe80` | XDATA at offset `0x80` |
| `0x0080` | CODE at offset `0x80` |

None accesses the SFR at `0x80`. Use a [peripheral binding](peripherals.md)
for SFRs. If the address is known at compile time, djnz51 can select
the memory instruction directly and skip the runtime tag test.

Casting a number to a pointer reserves no storage at that address.
Use a [RAM region attribute](porting-from-c51.md#require-a-ram-region-only-when-necessary)
or [reserve a CODE range](#externally-programmed-code) to keep the
linker from placing something else there. A [callback ID](#callback-dispatch)
is separate from the object address space.

## Placement

Let djnz51 place objects automatically unless a peripheral or assembly
routine requires a specific region. For declaration syntax, alignment
and fixed offsets, see [RAM region attributes](porting-from-c51.md#require-a-ram-region-only-when-necessary).
For reserved data in flash, see [externally programmed CODE](#externally-programmed-code).

File-scope objects and block-scope statics qualified with `const` default
to CODE. The compiler can fold scalar reads and omit unused objects.
When storage is needed, each named object has its own address. Reads use
`MOVC` and the same little-endian layout as RAM. The compiler skips the
RAM copy and startup initialization.

For direct reads from a CODE table, the compiler uses a single-byte
offset when the table fits in 256 bytes or the index range proves that
the byte offset fits. Otherwise it adds the high offset byte to DPH.
`MOVC A,@A+DPTR` adds the low byte with carry across page boundaries.

```c
#include <stdint.h>

static const uint16_t calibration[] = {1000, 1200, 1450, 1700};
static const uint16_t *const channels[] = {&calibration[3], &calibration[0]};
```

Both arrays can live in CODE. Removing the second `const` from
`channels` permits assignment to its pointer slots. The linker can still
place an initialized array in CODE if its address never escapes and
every reachable access is an indexed read. Several threads can read
the same table. A write to a slot in any thread requires RAM. The
qualification of the pointed-to values stays the same.

This optimization excludes thread-local arrays and arrays shared with
interrupt handlers.

Volatile and atomic objects, records with volatile or atomic members,
and objects with a [RAM constraint](porting-from-c51.md#require-a-ram-region-only-when-necessary)
use RAM.
Taking the address of a standalone `_Bool` in RAM forces it into a byte
in DATA, IDATA or XDATA. Other global RAM flags remain eligible for BIT
storage.

A multidimensional array occupies one contiguous allocation. Placement
costs count the bytes accessed in each selected field. A single-element
struct array uses the member layout of its sole element.

### Automatic storage and lifetimes

The compiler assigns fixed addresses at link time. Automatic objects
can share DATA, upper IDATA or XDATA when their contents are never
needed together. For example, two 700-byte buffers used together can
occupy the two halves of a 1,400-byte buffer after its last use. This
requires no run-time allocation or copying. Initialization still runs
each time execution reaches the declaration.

A function can pass a buffer to a helper and reuse its storage after
the call. The compiler checks the helper and any functions it calls for
uses that could retain the pointer. If the pointer escapes, the allocator
protects the buffer throughout its owner's activation. Static objects
keep their own storage.

If normal RAM placement fails, the compiler automatically tries a more
expensive search across DATA, upper IDATA and XDATA. This can take
considerably longer on tightly constrained programs. It honors required
regions, register banks, bit storage and the hardware stack.

The allocator separates the foreground and interrupt priorities that
can preempt one another. Handlers at the same priority can share storage.
Firmware-managed priorities must match the declarations.

Use the [memory map](listing.md#memory-map) to check a particular build.

### Externally programmed CODE

Use the C23 attribute `[[djnz51::code_at(address)]]` for data supplied
separately, such as a factory calibration value. Give one complete,
nonvolatile `const` object per file-scope declaration, without an initializer.
Use a scalar, fixed-size array or record. The address is an integer constant
expression in bytes. Use `extern` for declarations in a shared header.

```c
#include <stdint.h>

[[djnz51::code_at(0x1ffc)]] const uint8_t calibration[2];

uint16_t reference_mv(void) {
    return ((uint16_t)calibration[0] << 8) | calibration[1];
}
```

The example decodes a big-endian field. A native `const uint16_t` reads
little-endian bytes. The compiler knows the address but cannot assume the
contents. Reads use CODE memory and the address can be taken normally.

The memory map marks the range as external even when the object is unused.
A build fails if the range extends beyond the target, intersects another
reservation or overlaps the linked image. The linker does not relocate
functions around holes. The HEX file omits the reserved bytes. Configure
the programmer to preserve or restore them if it erases the page or chip.

## Character array initialization

Use `uint8_t` for CODE tables containing arbitrary bytes. For
signed byte tables, numeric initializers and bytes in string rows of
multidimensional arrays must fit −128 to 127. A one-dimensional signed
byte table can still use raw bytes such as `\xff` in a string initializer.

For [wide literals](compatibility.md#character-and-string-literals), use
an array of the corresponding unsigned element type. Array bounds,
indices and pointer arithmetic count elements. CODE placement and RAM
budgets count bytes, including the full width of any terminator.

## Binary resources

`#embed` reads a regular file as raw bytes. Each byte becomes an integer
constant from 0 to 255, with commas between values. There is no implicit
terminator. A quoted path is relative to the physical source or header
containing the directive, even after `#line`. If the file is absent there,
djnz51 tries each `-I` directory in order. Angle paths use only those
directories. Resource names and parameters can come from macros.

```c
#include <stdint.h>

#define ASSET "splash.bin"
#if __has_embed(ASSET) == __STDC_EMBED_FOUND__
static const uint8_t splash[] = {
#embed ASSET limit(32 * 16)
};
#endif
```

Compare `__has_embed` explicitly with `__STDC_EMBED_FOUND__` to exclude
empty files. djnz51 supports `limit`, `prefix`, `suffix` and `if_empty`.
An unsupported parameter makes the probe return zero.

The preprocessed bytes participate in the build cache key. The resource
uses the same placement and indexing rules as a handwritten initializer.

## Header definitions

You can put a shared function or variable in a header, as in C++.
For functions with external linkage, C11 rules take precedence. If a file
supplies an external definition, djnz51 uses it for every call. Otherwise
djnz51 lets the header supply the shared definition. The optimizer decides
independently which calls to inline.

| Definition in a header | What callers share |
| --- | --- |
| `static inline int f(void) { … }` | Each file has its own function and its own static locals. |
| `inline int f(void) { … }` | All files use the C external definition if supplied. Otherwise they share one matching body and its static locals. |
| `inline int x = 1;` | All files use one object. Inline variables are a djnz51 extension to C. |

The bundled library headers share their public functions across files.
For example, `&strlen` has the same value in every translation unit that
includes `<string.h>`. You can repeat a compatible prototype such as
`extern int (abs)(int);` before or after including `<stdlib.h>` in
multiple files. The prototype leaves the bundled implementation shared.

Use ordinary `static inline` helpers and `static const` lookup tables in
portable headers. The [whole-program optimizer](development/optimizer.md#whole-program-size-search)
can share code and tables when the result is smaller. Each file still
has its own static objects and function identities.

### Source-file-private functions

Use `[[djnz51::private]]` to keep a helper's name inside the source file
that declares it. This djnz51 extension works with any filename extension.
It implies internal linkage and accepts an explicit `static` or `inline`.
Put the attribute on every file-scope declaration of the function,
including its definition.

```c
// scale.h
#include <stdint.h>

[[djnz51::private]] int16_t twice(int16_t x) { return x + x; }
[[djnz51::extended_inline]]
inline int16_t scale(int16_t x) { return twice(x) + 1; }
```

```c
// main.c
#include "scale.h"
int16_t twice(int16_t x) { return x * 2; }  // An independent function
```

The call in `scale` binds to the helper in `scale.h`. An includer and
an included file cannot see each other's private names. Including the
same file again resumes its declarations. Normal declaration order and
local shadowing apply. A `#line` directive only changes reported locations.

Macros use the scope where they expand. A macro intended for callers
in other files therefore needs a visible function or wrapper. Privacy
controls name lookup only. A function pointer can still pass between files.

### Shared definitions

In this header, all callers advance one counter and use one lookup table.

```c
#ifndef SEQUENCE_H
#define SEQUENCE_H

#include <stdint.h>

[[djnz51::extended_inline]]
inline const uint8_t steps[] = {1, 3, 7};

[[djnz51::extended_inline]]
inline uint8_t next_sequence(void) {
    static uint8_t counter;
    return ++counter;
}

#endif
```

In your own code, include the header wherever you need it. Avoid
adding a separate prototype. A file-scope declaration such as
`extern uint8_t next_sequence(void);` or
`uint8_t next_sequence(void);` before or after the include makes
that file's body the C external definition. Only one file may do this.

File-scope `inline` variables can be mutable, `volatile`, `const` or
`constexpr`. Use `static inline` for a separate object per file. An
`extern inline` variable declaration without an initializer supplies no
storage. Inline variables cannot have placement attributes or thread storage.

### C11 portability

Applying `inline` to a typedef or a standalone tag declaration is an
error. A typedef can name a function type. For example, after
`typedef int F(void);`, the declaration `inline F f;` declares a function.

By default, djnz51 warns about three C11 constraint violations in user
code (C11 §§5.1.1.3 and 6.7.4).

* Applying `inline` to a variable.
* Defining a modifiable static or thread-local object in an inline definition with external linkage.
* Referring to a file-private function or object in such a definition.

The last two restrictions do not apply to `static inline` functions or
to a body that supplies the C external definition. A later file-scope
`extern` declaration in the same translation unit can make that distinction.

djnz51 also warns when the program uses a shared inline function without
a separate external definition. An unused function avoids this warning,
but its body still gets the checks above.

If you intend to use these extensions, put `[[djnz51::extended_inline]]`
before the inline function definition or inline variable as shown above.
The attribute takes no arguments. On `next_sequence` it silences both the
warning about `counter` and the warning about the missing external definition.
It leaves other diagnostics, linkage and inlining decisions unchanged.
Keep the attribute consistent across [matching definitions](#when-definitions-must-match).

For portable C11 with one shared counter, put the function body in a
single C file and its prototype in the header.

### When definitions must match

Repeated inline variable definitions must always match. For functions
without a C external definition, the check applies when the program uses
the function. A call in `if (0)`, a call from an unused function and
taking the function's address all count. A prototype alone or a reference
inside the operand of `sizeof` or `_Alignof` with a constant result does not.

Use the same tokens after preprocessing. Whitespace and comments are fine,
but changing a parameter name or writing `return (1);` in one file and
`return 1;` in another causes a mismatch. Check macro settings if the
diagnostic points to the same header in both files. djnz51 also compares
types, initializers and referenced storage. Identical spelling can still
refer to different file-private helpers or objects.

When a shared inline function directly calls a `[[djnz51::private]]`
helper, the compiler checks that the helper comes from the same source
file and has matching code and storage references in each translation
unit. This check follows calls to other private helpers. Taking the
address of a private function retains its per-unit identity.

### Differences from C++

| In separate translation units | djnz51 | C++ |
| --- | --- | --- |
| Both include a header defining `extern inline int f(void) { return 1; }` | Two external definitions, an error | Matching inline definitions are allowed |
| Both include a plain `inline` definition and both add `extern int f(void);` | Two external definitions, an error | The declarations leave the function inline |
| One defines `inline int f(void) { return 1; }`, another defines `int f(void) { return 2; }` | All calls return 2 | Violates the one-definition rule |
| Two plain `inline` bodies differ and nobody uses `f` | Allowed | Definitions must still match |
| One file defines `inline int f(void) { return 1; }`, another sees only `int f(void);` and calls it | The call uses the shared body | The caller needs a reachable inline definition |

C++ compilers need not diagnose all cross-file violations. For a header
that works the same way in both languages, use plain `inline`, keep the
definitions identical and include the header in every caller.

## Callback dispatch

A function pointer is a two-byte ID, even on targets with three-byte
object pointers. IDs are private to a build. Don't store them in
persistent data or use them as CODE addresses.

djnz51 follows assignments, arguments and return values from `main`
and the interrupt handlers to find the possible targets of each call.

* One known function gives a direct call.
* Multiple targets share a dispatch routine with one direct call per
  target. The extra call level can increase stack use.
* If djnz51 cannot resolve a reachable call, compilation fails.

Guard optional callbacks with `if (fn)`. Dispatch to known functions
has no runtime null check. If every caller passes null for a callback
parameter, djnz51 omits the dispatch table and traps if execution
reaches the indirect call.

The target set affects [recursion limits](#recursion), [interrupt
ownership](interrupts.md) and which frames can share RAM. Two variables
with the same signature can have different target sets. For example,
`main` and an ISR can each call a different constant index of a const
callback table without making both functions reachable from both
contexts.

Dynamic indices, copies through byte pointers and control-flow joins
can merge target sets. The compiler also merges targets across instances
of the same record member and overlapping union slots. If an interrupt
diagnostic names a function you didn't expect, check how the callback
was selected.

Callback arguments that are object pointers use full addresses. For
a variadic call, the argument block address precedes any hidden
[record result address](#aggregate-calls) and the target selector.
Casts between callback types preserve the ID. Convert back to a
compatible signature before calling.

## Recursion

A recursive call can reuse the current activation when the caller
returns the result unchanged. This works for self-calls and calls between
mutually recursive functions, even across source files. A void call
followed by a void return also qualifies. djnz51 evaluates all arguments
before replacing any parameters, so swapping parameters works.

```c
#include <stdint.h>

uint16_t gcd(uint16_t a, uint16_t b) {
    if (!b) return a;
    return gcd(b, a % b);
}
```

When every recursive call in a cycle reuses its frame, the cycle runs
as a loop with no depth counter or iteration limit. For example,
`even(255)` returns zero with a depth limit of one. The conditional
expression passes the result of `odd` back unchanged.

```c
#include <stdint.h>

uint8_t odd(uint8_t n);

[[djnz51::max_depth(1)]] uint8_t even(uint8_t n) {
    return n ? odd(n - 1) : 1;
}

uint8_t odd(uint8_t n) {
    if (!n) return 0;
    return even(n - 1);
}
```

When work remains after a self-call, djnz51 searches for a depth that fits
the complete image. Automatic frames grow together up to their individual
array limits. The compiler tries the largest sizes first, then searches
smaller sizes if placement or flash limits require it. Each automatic
function needs room for at least two active calls. See `Recursion` in the
map or the function header in the HTML listing for the selected depth.

The automatic limit can change when other code or data changes. It
doesn't prove that all inputs fit. To reserve a specific depth, put
`[[djnz51::max_depth(N)]]` on the definition. A build that cannot fit the
requested depth fails. A smaller explicit bound can save RAM and code
by keeping the arrays in directly addressable memory.
The argument must be an integer constant expression from 1 to 256. Count
simultaneously active invocations, including the first. Tail calls that
reuse a frame do not count again.

```c
#include <stdint.h>

[[djnz51::max_depth(8)]]
uint16_t factorial(uint16_t n) {
    if (n <= 1) return 1;
    return n * factorial(n - 1);
}
```

Here `factorial(8)` fits. Calling `factorial(9)` traps in an infinite
loop before writing beyond the reserved storage. Interrupts retain their
current settings. Validate inputs if exceeding the bound is possible.

Simple direct recursion saves each live scalar in a separate array of
up to 256 bytes. An extra byte per suspension distinguishes multiple
return sites. A recursive call with addressable locals, a mutual cycle or
a cycle through fixed-signature callbacks uses a contiguous reservation
of up to 256 bytes instead. Every recursive component has its own bound.
The smallest explicit `max_depth` on any member governs the entire
component, including unannotated members. Without annotations the linker
sizes the reservation automatically. Each call that suspends a member
adds one level, including calls through resolved callbacks. A tail jump
does not suspend the caller. A caller with resident objects
such as addressable locals keeps its frame even at a return statement.
Other members of the same cycle can still reuse their own frames.

For example, both functions here share a depth of nine. Calling
`a(8)` returns 29. Calling `a(9)` exceeds the bound.

```c
#include <stdint.h>

uint16_t b(uint8_t n, uint8_t k);
[[djnz51::max_depth(9)]] uint8_t a(uint8_t n) {
    if (!n) return 1;
    return b(n - 1, 2) + n;
}
uint16_t b(uint8_t n, uint8_t k) {
    if (!n) return k;
    return a(n - 1) + k;
}
```

Each externally called entry keeps its ordinary calling convention.
Internal edges use jumps and continuation labels. The hardware return
stack therefore depends on the acyclic calls, register saves, helpers
and interrupt nesting. Recursive depth does not add hardware return
addresses. Interrupt handlers cannot be called as ordinary functions.
Cycles through `main` are rejected. A component supports up to 256
suspending call sites.

### Recursion in XDATA

Use a byte budget to make more of the device's XDATA available for
recursion. For example, build [the sum example](../benchmarks/recursion.c)
from the project root with

```sh
djnz51 -target efm8lb12f64e -recursion-stack=512 -html -o sum.hex benchmarks/recursion.c
```

Each suspended call saves the two bytes of `n`. The outer activation
needs no resident storage. The 256 recursive steps of `sum(256)` fill
the 512 bytes and return 32896. The default single-array limit allows
128 steps, so that input traps in the default build.

The budget is a contiguous XDATA reservation per execution context
that needs it. The foreground and each interrupt entry use separate
reservations. Recursive components reached from the same entry share
a stack, including nested components. Acyclic programs reserve nothing.
The linker checks the actual layout, including other XDATA objects.
Choose zero or omit the option for the bounded model.

Each active invocation retains storage for aggregates, volatile locals
and objects whose addresses can escape. A pointer into a suspended
caller still designates that caller's object. The compiler saves other
live values at the call site. Different paths can consume different
numbers of bytes. A continuation byte distinguishes multiple sites.
With a single site and no other storage a byte tracks each suspension.

A byte budget and an explicit depth limit both apply. The first limit
reached traps before a new frame is written. The automatic depth in
the [map](listing.md#memory-map) estimates the number of activations
from an empty stack using the largest frame. Smaller frames can fit more
calls. Suspended outer components leave less space for inner ones.
Validate input bounds for the actual call paths.
