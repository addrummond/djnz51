# C compiler bug probes

[These simulator tests](../../internal/mcs51/history_test.go) exercise failure
modes suggested by public compiler reports. Each program is an original
8051 example. Some reports concern other targets or depend on language
extensions. The probes isolate a related C operation with a predictable
result on djnz51. A pass covers that operation in the tested program,
without establishing the cause or validity of the original report.

To investigate a new failure, start with [the method](#how-to-build-a-probe-family).
To locate existing tests, see the [inventory](#probe-inventory),
[two-input cases](#two-input-tests), [union initializers](#union-initializers),
[aliasing and lifetime](#aliasing-object-lifetime-and-sequencing) or
[numeric boundaries](#numeric-boundaries).

Run the group with the ordinary Go toolchain from the repository root.

```sh
go test -count=1 -v -run 'TestHistorical|TestDiscardedVolatileReads|TestNestedUnionInitializerCursor|TestUnionDesignatorSequences|TestSDCCVolatilePointerLoadRetained|TestEncodingPrefixTokens|TestUnterminatedPrefixedLiteral' ./internal/mcs51 ./internal/ir ./internal/cpp
```

## How to build a probe family

1. Search public issue trackers and patch discussions for a failure mechanism.
   Useful search terms combine an operation with a symptom, such as
   `sizeof VLA side effect`, `array member qualifier` or `volatile load eliminated`.
   Split searches across compilers and compare the leads with the tests already
   here. Keep a link, the language rule and a small original example. A report
   can suggest a useful test even if its resolution is disputed.
2. Establish a result independently. Specify the dialect, integer widths and
   permitted input range. Exclude unsequenced updates, signed overflow in
   portable probes, invalid shifts, reads of padding and unspecified evaluation
   orders that could change the answer. Keep implementation-specific tests
   separate. For a disputed example, isolate a smaller case with a clear answer.
3. Vary one feature at a time, then combine features. For example, replace
   `a[i++]` with `*(i++ + a)`, then put the array in a struct, change the
   element width or compute the struct address at runtime. Include a control
   where the expected behavior changes. Use an invalid declaration alongside a
   valid one when a constraint matters.
4. Check translation and execution separately. The optional Clang check uses
   freestanding C11 on MSP430 with unsigned plain char to approximate the
   integer model. It checks diagnostics and static assertions. It cannot
   establish 8051 runtime behavior. For execution, compile each spelling as a
   separate whole program so the optimizer cannot share a result between
   variants. Run the linked image in the Go simulator and compare *each*
   variant with an independent Go calculation over all 256 byte inputs.
5. Observe side effects independently of the returned value. Save the old
   value, final memory and final pointer or index in separate result fields.
   For volatile reads, step the simulator and change memory after the store
   before resuming. An unchanged answer can reveal a missing reload.
6. Reduce a mismatch to the smallest failing expression and its passing
   neighbor. Recheck the language rule and the generated instructions before
   assigning blame. Retain both forms as regression tests, fix the shared
   mechanism and expand around the boundary. Move on when new variants
   repeatedly exercise the same path.

[Expression families](../../internal/mcs51/history_equivalence_test.go) include
a control for [C11 6.5.3.4 paragraph 2](https://www.sigbus.info/n1570#6.5.3.4p2).
With a pointer to a row of runtime length, `sizeof *p++` measures the whole
row and advances the pointer. With a fixed row, the pointer stays put.
The tests also exercise reversed subscripts and a conditional pointer.

[Conditional pointer probes](../../internal/mcs51/history_composite_test.go)
extend [SDCC 4370](https://sourceforge.net/p/sdcc/bugs/4370/) to fixed,
incomplete and variable-length rows. Reverse the arms and check the size,
the side effect inside `sizeof` and the stride of a nested row.
[C11 6.2.7p3](https://www.sigbus.info/n1570#6.2.7p3) gives a known constant
size priority over a runtime bound. The tests also distinguish a null
pointer constant such as `(void *)0` from a variable of type `void *`
and check the combined target qualifiers with `_Generic`.

[SDCC 4349](https://sourceforge.net/p/sdcc/bugs/4349/) suggests putting a
compound literal with a side effect inside an unbraced `if`. The same
suite checks the selected value and the count of updates for arrays of
records and pointers. Compare the address of a one-element record array
across file-scope literals, automatic literals, named arrays and members.

[Translation probes](../../cmd/djnz51/compatibility_test.go) draw on
[GCC 68162](https://gcc.gnu.org/pipermail/gcc-patches/2015-December/437092.html)
for qualified rows, [GCC 91815](https://gcc.gnu.org/legacy-ml/gcc-patches/2019-09/msg01235.html)
for block scope, [GCC 29129](https://gcc.gnu.org/legacy-ml/gcc-patches/2009-02/msg00133.html)
for prototype bounds and [TinyCC's array member discussion](https://www.mail-archive.com/tinycc-devel%40nongnu.org/msg11643.html)
for qualifier propagation. [Clang 190858](https://github.com/llvm/llvm-project/issues/190858)
suggests testing where initialization continues after an array designator.
The execution probes use individual bytes to avoid relying on how overlapping
string initializers are interpreted.

For matrices of pointers, vary both the parameter declaration and the
argument expression. [SDCC 4249](https://sourceforge.net/p/sdcc/bugs/4249/)
motivates checking the stride after a row pointer increment. Use rows of
different lengths and distinguish the two rows by their contents.
[SDCC 4105](https://sourceforge.net/p/sdcc/bugs/4105/) suggests comparing
unnamed prototypes with named definitions. Check that changing a trailing
dimension or the pointed-to type produces a diagnostic.
[SDCC 4164](https://sourceforge.net/p/sdcc/bugs/4164/) and
[SDCC 1457](https://sourceforge.net/p/sdcc/bugs/1457/) suggest moving pointer
arrays into typedefs and struct members. Check separately whether the pointer
slot can be updated and whether its target can be written.

[Bit-field and promotion probes](../../internal/mcs51/history_bitfield_test.go)
compare the value of an assignment with a separate read of the field.
Sweep widths across the byte boundary and update a neighboring field in
the right operand, both directly and through a call. For dispatch, use
signed fields and wide case labels with identical low 40 bits
([SDCC 4383](https://sourceforge.net/p/sdcc/bugs/4383/)). For conditional
promotion, mix a negative signed byte with an unsigned byte and widen the
result so a signedness error stays visible
([SDCC 4337](https://sourceforge.net/p/sdcc/bugs/4337/)).

The [GCC discussion of generic selection and bit-fields](https://gcc.gnu.org/legacy-ml/gcc/2016-02/msg00310.html)
suggests separating tests of integer promotion from tests of expression
category. Use unary plus to force promotion before matching a type.
To test category, select a bit-field with `_Generic` and apply `sizeof`
directly, then repeat with a promoted value. Only the first requires a
diagnostic. Check invalid addresses even inside unevaluated expressions.

Run the focused checks with Clang available on PATH, or omit
`DJNZ51_TEST_CLANG=1` to run just the djnz51 checks.

```sh
DJNZ51_TEST_CLANG=1 go test -count=1 -run 'TestC11Compatibility|TestHistorical(Equivalent|BitField|ConditionalPromotion|WideCase)|TestSDCCVolatilePointerLoadRetained' ./cmd/djnz51 ./internal/mcs51
```

For a larger reproducible run including the generated suites, use

```sh
DJNZ51_TEST_CLANG=1 DJNZ51_C11_CASES=1200 DJNZ51_SEQUENCE_CASES=2000 go test -count=1 -timeout 15m ./...
```

## Probe inventory

Each single-input value probe runs a linked image on all 256 byte inputs and checks
the response against a Go calculation. The port probe follows the actual
instruction path, since the optimizer can share a single read instruction
among several source expressions.

| Lead | What the probe checks |
| --- | --- |
| [EGCS 1.1.1 loop motion fixes](https://gcc.gnu.org/pipermail/gcc-announce/1997/000011.html) | A loop must observe a global changed through a pointer in a helper. |
| [GCC 14755](https://bugs.debian.org/cgi-bin/bugreport.cgi?bug=241255) | The loop tests the old signed bit-field value. Decrementing zero leaves −1 and preserves its neighbor. |
| [GCC 21402](https://gcc.gnu.org/legacy-ml/gcc-bugs/2005-05/msg00719.html) | A character pointer can update either byte of a 16-bit object. A subsequent word read must see the write. |
| [GCC 21985 and 22051](https://gcc.gnu.org/legacy-ml/gcc/2005-06/msg00999.html) | Subtracting from one past the array recovers the correct element. Comparisons of pointers within one array preserve ordering and equality. |
| [GCC 22000 and 22043](https://gcc.gnu.org/legacy-ml/gcc/2005-06/msg00999.html) | Discarded values still require volatile reads. Short-circuited operands must stay unevaluated. Omitted aggregate members start at zero on every loop entry. |
| [Clang 8542](https://lists.llvm.org/pipermail/llvm-bugs/2010-November/015499.html) | A 32-bit rotation followed by masking preserves the selected bits. Both shift counts are strictly between 0 and 32. |
| [Regehr's signed character investigation](https://blog.regehr.org/archives/482) | A prefix increment narrows before comparison. A separate return test checks sign extension and division of negative values. |
| [Clang 13326](https://lists.llvm.org/pipermail/llvm-bugs/2012-July/024198.html) | Promoted byte operands yield the correct remainder, including 232 % 78 = 76. |
| [Clang 19670](https://lists.llvm.org/pipermail/llvm-bugs/2014-May/034055.html) | An early exit from nested loops preserves the iteration count. |
| [Clang 26994, discussed in Skeletal Program Enumeration](https://helloqirun.github.io/papers/pldi17_qirun.pdf#page=12) | A jump back to a loop test preserves updates through the address of a local. |
| [LLVM 63336](https://github.com/llvm/llvm-project/issues/63336) | A volatile condition controls a backward jump. The loop must see changes to the condition and accumulator. |
| [LLVM 76789](https://github.com/llvm/llvm-project/issues/76789) | Taking the address of a by-value argument produces a usable object with a distinct one-past address. |

## Two-input tests

[The paired probes](../../internal/mcs51/history_matrix_test.go) compile one
image per case. Each runs on all 65,536 pairs of input bytes. The harness
writes the inputs after startup and compares all 32 output bits with a Go
calculation. The exhaustive domain is the two input bytes, even for
operations on wider integers.

| Lead | What the probe checks |
| --- | --- |
| [GCC 5793](https://gcc.gnu.org/legacy-ml/gcc-prs/2002-02/msg00763.html) | Comparisons use the narrowed result of an assignment or compound assignment. |
| [GCC 78447](https://www.mail-archive.com/gcc-bugs%40gcc.gnu.org/msg514832.html) | Extracting bytes after a variable logical shift preserves the surviving bits. |
| [GCC 93434](https://gcc.gnu.org/pipermail/gcc-bugs/2020-February/690656.html) | A whole-struct snapshot between field updates retains the intermediate values. |
| [GCC 126567](https://gcc.gnu.org/bugzilla/show_bug.cgi?id=126567) | A conditional load sees the value before a store through the same pointer. |
| [GCC 126490](https://gcc.gnu.org/bugzilla/show_bug.cgi?id=126490) | Comparing AND with XOR yields a logical zero or one for both Boolean and byte inputs. |
| [Clang 45191](https://lists.llvm.org/pipermail/llvm-bugs/2020-March/082148.html) | Unsigned arithmetic wraps before comparison. The probe avoids signed overflow. |
| [LLVM 68855](https://github.com/llvm/llvm-project/issues/68855) | A complemented 13-bit field narrowed to unsigned short widens with zeros. |
| [LLVM 107130](https://github.com/llvm/llvm-project/issues/107130) and [107239](https://github.com/llvm/llvm-project/issues/107239) | Compound literals, arrays of unions and copies of larger alternatives preserve every initialized member and zero omitted fields. |
| [LLVM 69744](https://github.com/llvm/llvm-project/issues/69744) | An update loop over overlapping slices observes writes in iteration order. |
| [LLVM 31000](https://github.com/llvm/llvm-project/issues/31000) | A loop observes its updated bound even with an unreachable read behind a volatile guard. |

The matrix also varies signed and unsigned division, rotation, mixed
comparisons, conditional updates and seven packed field widths. It checks
both the assignment result and the two neighboring fields after an update.

## Union initializers

[Front-end tests](../../internal/ir/initialize_test.go) check the initial
bytes directly. They cover brace elision, explicit braces, array and
member designators, and nested unions inside structs and arrays.
A generated test enumerates all 1,296 sequences of four choices from
six designators. Writes to different fields of one struct accumulate.
Switching to the other union member and back starts a fresh initializer,
so an omitted field of the final struct must be zero.

## Aliasing, object lifetime and sequencing

[Aliasing tests](../../internal/mcs51/history_alias_test.go) vary which
arguments point at the same byte. A helper can change the caller's view
through either a store or a change to a global pointer, as in
[SDCC 1618050](https://sourceforge.net/p/sdcc/mailman/message/13880102/).
For [SDCC 4298](https://sourceforge.net/p/sdcc/bugs/4298/), the harness
steps the CPU until a store through a volatile pointer executes, changes
the byte externally and resumes the image. A subsequent load must return
the external value. This catches forwarding that an ordinary run with
unchanging memory would miss.

[Lifetime tests](../../internal/mcs51/history_lifetime_test.go) use a backward
jump within one block to evaluate a compound literal repeatedly. The saved
pointer must designate the same object and see the new contents, as in
[C11 §6.5.2.5 example 8](https://www.sigbus.info/n1570#6.5.2.5).
Other cases verify that a by-value copy has independent storage and that
startup address patches respect overriding union initializers, including
partial overlaps and adjacent pointers.

[Sequencing tests](../../internal/mcs51/history_sequence_test.go) draw on
[GCC 54907](https://gcc.gnu.org/pipermail/gcc-bugs/2012-October/423784.html)
and [SDCC 1838000](https://sourceforge.net/p/sdcc/mailman/sdcc-devel/thread/E1IwDwi-0006we-Mn%40sc8-sf-web23.sourceforge.net/).
The pointer cases check both the selected element and the final pointer
after prefix, postfix and compound updates. The generator combines byte
and bit-field operations with `&&`, `||`, `,` and `?:` so that multiple
updates to the same scalar are sequenced. Each seed produces a C expression
and a Go evaluator. The harness checks the expression result and all three
mutable fields for every byte input. The default run covers 64 seeds.

```sh
DJNZ51_SEQUENCE_CASES=10000 go test -count=1 -run '^TestHistoricalSequencing$' ./internal/mcs51
```

## Numeric boundaries

[Numeric tests](../../internal/mcs51/history_integer_test.go) exercise every
pair of signed and unsigned integer types at 8, 16, 24, 32 and 64 bits.
They check conversions, comparisons, products, quotients and remainders
using the target's signed wrapping rules. Division skips zero divisors
and the signed minimum divided by −1. Related probes exercise every legal
shift count after promotion, including a comparison that feeds a branch
([SDCC 1154](https://sourceforge.net/p/sdcc/bugs/1154/)), and switch
selectors near sign and byte boundaries. Floating-point probes check
truth values, signed zero and negation for all three precisions.

[Preprocessor tests](../../internal/cpp/macro_test.go) cover literal prefixes
that are also macro names, including stringification and token pasting.
Recognizing an encoding prefix during preprocessing is independent of
whether the compiler supports that character type.
