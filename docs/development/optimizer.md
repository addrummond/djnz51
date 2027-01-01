# Whole-program optimization

For firmware tuning, see [optimizing for speed](../speed.md) and
[reading an optimized listing](../listing.md). This guide describes the
passes that operate on the [frontend's intermediate representation](frontend.md#phase-contracts)
and the linked machine code.

## Where to start

* **An expression costs more than expected.** Trace [constant evaluation](#call-evaluation),
  [partial values](#partially-known-integers), [byte arithmetic](#integer-promotions-and-byte-arithmetic)
  and [instruction selection](#backend-instructions).
* **A loop or switch expands.** Check [countdown eligibility](#counting-loops),
  [constant tables](#loops-over-constant-tables) and [switch dispatch](#state-machines-and-switch-dispatch).
* **A change saves instructions but grows the image.** Check [whole-program search](#whole-program-size-search),
  [registers and shared helpers](#register-and-helper-allocation) and
  [frame placement](#recursion-and-frame-placement). Compare all translation
  units together, including startup, tables, stack and interrupt costs.
* **Rebuilds differ or slow down.** Check [identity and scope](#names-and-numeric-identities)
  and [cache reuse](#build-cache). [Compare warm and clean builds](testing.md#compiler-resource-measurements)
  before interpreting timings.

When adding a rewrite, keep a [small independent test](historical-bugs.md#how-to-build-a-probe-family)
and exercise the case that prevents the rewrite as well as the case that
enables it. See [robustness checks](testing.md#maintaining-coverage)
for testing live effects and interactions.

## Linked scalar constants

After checking all translation units, [constant propagation](../../internal/ir/code_objects.go)
replaces direct reads of initialized, immutable scalar objects with their
target values before soft-float lowering. This can eliminate a conversion
or arithmetic helper even when the definition lives in a different file.
Address uses still go through normal placement. Volatile, atomic,
thread-local, RAM-constrained, fixed-address and relocatable objects are
excluded from this early pass. C constant expression checks run first.

## Integer identities

The [constant folder](../../internal/ir/fold.go) tries a separate image
when it can simplify integer multiplication by 1 or −1, division or
remainder by 1, or subtraction or XOR of equal operands. For example,
`x / ((y - y) | 1u)` reduces to `x` for an ordinary unsigned variable
`y`. Separate volatile or atomic reads may differ and must still execute.
The backend compares linked sizes after inlining and placement because
a shorter expression can reduce opportunities to share instructions.

For an unsigned word multiplied by a power of two, the backend can
shift a dying operand in place. A multiplier of 256 or more only needs
the low input byte. Shift it into the high result byte before clearing
the low byte. When both inputs fit in a byte the hardware multiplier
supplies both result bytes directly. [JPEG block placement](../../benchmarks/jpeg_block.c)
exercises the word case for both coordinates of an eight-pixel block.

For a wide product by a low mask such as 65535, the backend can
subtract the input from a shifted copy. Whole-byte shifts only need
a different choice of source lanes. For a general 32-bit product in
hot code, the speed search can use ten byte products. Terms starting
at bit 32 or higher cannot affect the result. This expansion competes
for the same flash budget as shift unrolling and inlining.

For one hot function with arithmetic and placement choices, the search
can price up to 32 edits in one linked image. It keeps the group if it
fits and improves the estimated score. Otherwise it retries placement
and constant shifts individually. Statement annotations retain separate
trials and byte budgets. A constant left shift by one already uses
one pass through the bytes, so the speed search skips that trial.
A right shift by one can still benefit from a specialized sequence
when the result is narrowed.

After placement, an indirect access confined to one RAM space only
needs the low address byte. Stored pointers, CODE reads and mixed-space
accesses retain the tag or high byte. The peephole pass can reuse both
outputs of `DIV AB` when the next division has identical inputs and
saving the quotient preserves the dividend, A and B.

## Multi-byte arithmetic

[Byte demand](../../internal/mcs51/demand.go) uses operand bounds to
omit high bytes known to be zero. For AND either zero operand clears
the result byte. OR and XOR copy the other byte. A constant left shift
also produces zero low bytes. Adding such a value or subtracting it
cannot generate carry or borrow in those bytes.

For unsigned shifts by one less than a multiple of eight, the backend
moves whole bytes and rotates one bit in the opposite direction.
The [soft-float routines](../../internal/ir/runtime/softfloat.h) keep seven
rounding bits below the significand and one overflow bit above it.
This puts normalization and exponent extraction on these shift counts.
For a direct unsigned update `x = (x >> 1) | (x & 1)`, the last rotate
leaves the discarded bit in carry so the backend can preserve it as
a sticky bit without reloading the original word. The scheduling pass
also removes a carry clear on the fallthrough edge of `JC` or `CJNE`.
Both guarantee a clear carry there. A branch into the clear prevents
that rewrite.

The packer reads the sign from bit 7 of its first argument. This lets
the caller pass an operand's high byte or the XOR of two high bytes.
The other seven bits are ignored.

Multiplication and division share a loop that decodes both operands.
For each precision, [float lowering](../../internal/ir/float.go) checks
whether every product has a known normal right operand. Multiplication
can put a constant on the right after evaluating both inputs. When
this check succeeds, the helper only classifies the left operand.
Division fills the entire word with quotient bits. For normalized inputs
the ratio is in [½, 2), so the result needs at most one right shift
before rounding, apart from gradual underflow. If the program uses only
products and quotients, specialization drops the left-shift loop used
by addition and integer conversions.

## Reset and RAM initialization

Reset falls through to startup when the image has no interrupt vectors
or trial placement gap. [RAM initialization](../../internal/mcs51/storage.go)
uses a single loop on EFM8 when the two clear counts fit in eight bits
and the larger is at most 125% of the smaller. R0 counts down through
internal RAM while DPTR advances through on-chip XDATA. The shorter
range can therefore include unused RAM up to the longer count. The loop
stays within allocatable RAM. Classic targets keep separate loops to
avoid extra writes on an external bus.

## Register banks and DATA placement

The [bank pass](../../internal/mcs51/bankuse.go) examines the selected
call graph after register allocation. For each dedicated interrupt bank
it combines explicit and implicit register uses across all handlers,
callees and calling conventions. It ranks one-byte DATA objects by the
number of instructions that can use a shorter register form. After
repacking it checks register use again before replacing direct operands.
Any conflict discards the candidate.

When staged arithmetic and idle bank slots are both available, the
compiler tries one additional layout combining them. It preserves
the ordinary object order and checks the proposed slots against the
registers actually used by the shorter arithmetic sequences. This
additional layout uses ordinary page placement without the final bias
sweeps. Existing layouts still compete with their full search budgets.

For code running in bank 0, a sequence of immediate or accumulator
stores can use register encodings when the destination bytes fall
within one available bank. Each store saves one byte. Banks 1 and 2
cost four bytes to enter and leave with bit instructions. Bank 3 costs
six using two `XRL PSW,#0x18` instructions. Only untargeted source
markers can separate stores. Interrupt entry accounts for every bank
select bit that can be live during a sequence.

The [allocator](../../internal/place/place.go) tries putting the object
with the greatest estimated savings at the first available bank start.
It scores stores to the first eight bytes of arrays and records, keeps
the assigned storage spaces and limits direct memory to the ordinary
layout's high-water mark. The final comparison includes startup, interrupt
wrappers, shared code and page placement. The original image wins ties.
Thread builds keep the scheduler's register conventions.

## Counting loops

The [loop analysis](../../internal/ir/countdown.go) starts at an IR back
edge. It finds the initializer, test and update of a private integer
counter, then follows the control instructions in their target types.
The body can contain calls, branches and nested loops. A jump into the
loop from outside, an escaped counter address or a volatile or atomic
counter prevents the rewrite. The analysis handles leading and trailing
tests, including a jump to a trailing test before the first iteration.

For a counter used only for loop control, the compiler tries a byte
countdown when the control path admits 1 through 256 iterations. An
early exit still leaves the loop immediately. A count of 256 starts at
zero and wraps to 255 on the first decrement. The compiler compares
complete linked images with and without the eligible countdowns as a
group. The [unroller](../../internal/ir/speed.go) substitutes the original
counter value at each body entry and restores its final value on exit.
Forward branches stay within each copy. A `continue` advances to the
next copy or the final store. A return leaves the function from its own
copy. A branch leaving the loop could require a different final counter
value and prevents unrolling.

Only level 3 hot functions and statements enter the loop expansion search.
For budgeted statements and loops above the full expansion limit, the
selector also considers pairs of iterations. Each copy retains the
original counter update. A separate byte countdown controls the number
of pairs. This requires a side-effect-free header test, an even count of
at least four and at most 8,192 copied IR instructions. The two forms
compete for the same back edge and cannot be applied together.

### XDATA byte copies

[Copy analysis](../../internal/ir/bytecopy.go) traces a private counter
and requires consecutive increasing indexes, a single byte load and
a matching store. The final counter must be unobserved. Both accesses
retain their order on every iteration, including for volatile arrays.
[Library expansion](../../internal/ir/memcpy.go) also tries a linked
candidate for a constant-sized bundled `memcpy` between the starts of
named global unsigned byte arrays. The destination remains the return
value. Dynamic lengths and unknown pointers keep the library path.

After placement the [selector](../../internal/mcs51/bytecopy.go)
uses the following forms for two XDATA arrays.

* On SB1, DPTR reads the source and R0 writes the destination with
  `MOVX @R0,A`. Other profiles leave P2 and EMI0CN under firmware control.
* If the page pairs differ by a constant XOR and their low bytes match,
  exchange pages through DPH and advance with `INC DPTR`.
* For two ranges each contained in a single page, keep the low bytes
  in R0 and R1 and count in B.
* For other crossings, add the displacement to DPTR and then add the
  reverse displacement plus one. B holds the byte during address arithmetic.

For successive constant XDATA addresses, the backend can replace a
reload with `INC DPTR`, including across a page boundary. A forward
join retains the address only when both DPL and DPH agree on every
incoming path. A call, unknown write or back edge invalidates it.

The selected loops use one DPTR. None of the target profiles provides
a second DPTR or automatic pointer updates. Run `TestXDataCopy` and
`TestXDataMemcpy` in `internal/mcs51` for linked simulator probes.

### Derived values and bounds

[Induction reduction](../../internal/ir/induction.go) evaluates integer
expressions of the counter and literals over every possible iteration.
The pass bounds the table at 65,536 values per loop and skips cyclic
bodies. A condition with the same truth value throughout the sequence
can lose its test. A constant difference between successive values
allows one initialization and an addition at each loop update. Identical
sequences share storage. An unsigned update preserves modular results
and avoids signed overflow on the unused final increment.

For example, `a[2*i+1] = 7*i+3` starting at zero can use a pointer
starting at `a+1` and a value starting at 3. The pointer advances by
two elements and the value by seven. The compiler checks the complete
byte range of each access against the array extent and requires a
constant byte displacement. Pointer storage can shrink after placement.
Each access stays in its original branch and advances occur on the
loop update path, including after `continue`. The linker compares this
candidate separately because extra live values can increase RAM use.

After register allocation, the [IDATA cursor pass](../../internal/mcs51/cursor.go)
keeps a byte address in R0 through a straight-line counted loop. A second
stream can use R1 for stores from direct RAM. The address registers must
be free throughout the loop and the displaced cursors must die on exit.
Across forward branches, the pass tracks which index registers address
the current or next byte. Replacing an address calculation with `INC R0`
requires agreement at every incoming edge and dead accumulator and carry
results. Calls, clobbers and unresolved back edges discard these facts.
The pass counts incoming edges across the program and computes liveness
only in functions with a potential cursor. It skips functions that jump
to a shared exit outside the body.
After substituting an increment, the pass checks which register copies
of the index are still needed on any path and drops unused copies.

For a fully unrolled hot loop shifting comparison bits into an unsigned
word, subtraction supplies the less-than bit in carry. The compiler can
collect the complement of a greater-than-or-equal test and XOR the
inserted bits once after the loop. It requires a private word, a single
update on every continuing path and no reads of intermediate values.

For runtime limits, [branch facts](../../internal/ir/guards.go) track
ordered comparisons of private integers, parameters and constants.
A second `i < n` test can disappear inside the loop even if neither
value is known. A write to either operand invalidates the fact and
only facts shared by all incoming paths survive at a join. The compiler
does not insert implicit checks on ordinary C array accesses.

For unsigned word comparisons against a nonzero multiple of 256,
the [word selector](../../internal/mcs51/words.go) tests the high byte
by adding the negated high byte of the threshold. Carry is set when
the word reaches or exceeds the threshold. Volatile reads still fetch
the low byte first.

The [update selector](../../internal/mcs51/update.go) combines a byte
decrement and nonzero branch into a single `DJNZ` for direct RAM.
A register counter takes two bytes and a direct RAM counter takes three.
Branch layout uses the selected width and expands distant branches
when the signed displacement would exceed one byte.

## One-element arrays

A load or store that spans the entire backing array has only one valid
byte offset, zero. The [offset pass](../../internal/ir/array_offsets.go)
compares the access width with the linked RAM object or CODE table size.
For example, `a[i++]` on a single unsigned word can access `a[0]`
directly while still incrementing `i`. Calls and volatile reads in
the index retain their effects.

Forming `&a[i]` can produce a one-past pointer, so it keeps the index.
A parameter declared as `a[1]` can refer to a larger array. Only a
known backing object supplies a bound. Recursion save arrays whose
depth depends on final RAM placement have no fixed size at this stage.

## Right shifts

When a word shifts left and takes a comparison bit at the low end,
the selector can rotate the bit in through carry. For promoted unsigned
bytes this includes comparing a sum or difference cast back to a byte.
The cast keeps the low byte in A. A guard such as `if (x < y) return;`
can supply both `x - y` in A and a clear carry on the continuing edge.
Reuse requires unchanged nonvolatile operands and a single incoming edge.

[Value numbering](../../internal/mcs51/values.go) retains register
copies across forward bit tests. For example, a second test of another
bit in the same byte can reuse the accumulator if every incoming path
preserves the value.

The pass also tracks the last byte
built by rotating bits into zero. Until eight bits have entered the low
byte, a rotate leaves carry clear. An immediately following rotate of
a known zero high byte then leaves both A and carry unchanged. A join
can preserve the partially filled byte through its value ID, but the
carry proof ends at any branch target.

When only one byte of a shifted intermediate is needed, the selector
can extract it from two adjacent bytes. For offsets of two through six
bits it replaces the low bits of the first byte with those of the second
using XOR and a mask, then rotates the result into place. This also works
for signed shifts when none of the requested bits come from sign extension.

For a logical word shift by four, the low byte of the result combines
two nibbles. The selector uses XOR and a mask to replace the low nibble
of the low input byte with the low nibble of the high byte, then swaps
nibbles. A two-bit logical shift can use two straight-line rotate chains.
For a word `x` and byte `h`, the expression
`(x >> 1) | ((unsigned)h << 15)` can rotate bit zero of `h` into carry
and then through the two bytes of `x`. This changes the order of reads,
so the selector requires nonvolatile direct storage.

When only the low result byte is live and a constant right shift leaves
fewer than eight bits, the [shift selector](../../internal/mcs51/demand.go)
reads just the highest source byte. For example, converting a 16-bit
`x >> 10` to a byte needs two shifts of the high byte. Arithmetic
shifts copy the sign through carry for one or two steps. For larger
counts the selector biases the signed byte by 128, performs a logical
shift and subtracts the shifted bias.

For variable logical shifts, a test of bit 3 of the count can select
a whole-byte move before the rotate loop. A 32-bit shift can also
move two bytes for bit 4. The speed search estimates half the legal
count range for the ordinary loop and four rotations after byte moves.

## Division and remainder

The [8051 backend](../../internal/mcs51/remainder.go) uses bounds on
nonnegative operands to choose a smaller sequence. A constant power of
two turns remainder into a mask. If the dividend is below twice the
minimum divisor, a single subtraction and a borrow test suffice.
Ordinary byte operands can use the one-byte `DIV AB` instruction.
This also works on the magnitude of a signed word in −255…255 with a
positive byte divisor. For example, the difference of two unsigned bytes
fits this range after integer promotion. Negating the result for negative
inputs implements truncation toward zero and preserves zero remainders.

For a wider nonnegative dividend divided by a literal power of two,
the selector skips whole low bytes and shifts the remaining bytes right.
The shift loop keeps intermediate high bytes even if the final result is
truncated. For example, `(unsigned char)(x / 512UL)` shifts the upper
three bytes of a 32-bit input once. Skipping a byte prevents in-place
register reuse because a rotate could overwrite the next source byte.
For a signed dividend that may be negative and a positive divisor
`2^k`, add `2^k - 1` only to negative dividends and use an arithmetic
right shift. This rounds toward zero without negating the minimum
signed value. For division by two the sign bit supplies the carry into
the addition. Larger powers use a mask derived from the sign. The
[cubic midpoint example](../../benchmarks/cubic_midpoint.c) rounds after
each subdivision, including for points with negative coordinates.

For a signed remainder by the same positive power of two, copy the
low `k` bits of the dividend. When these bits are nonzero and the
dividend is negative, set all remaining bits. This subtracts `2^k`
from the masked value while keeping exact multiples at zero. If only
the low `k` bits are needed, the sign check disappears entirely.
[Fixed-point motion](../../benchmarks/fractional_step.c) uses the same
sample for the whole steps and the fraction left over.
The [PNG row example](../../benchmarks/png_row.c) uses division by eight
to round a one-bit row up to a whole number of bytes.

For a variable word divisor the backend consumes the high dividend
byte first. If the divisor fits a byte, `DIV AB` gives the high quotient
byte and the initial remainder. Otherwise the high quotient byte is
zero and the high dividend byte is the remainder. Both paths need only
eight more shift-and-subtract steps. The backend tests the high divisor
byte only when the proven magnitude range spans both cases. For
example, division by 981 skips the hardware divide entirely, while
division by a signed value in −255…255 uses it without a runtime test.

The [backend selector](../../internal/mcs51/quotient.go) can keep both
results of a division for adjacent quotient and remainder assignments
to independent locals, in either order. It checks the wiring of both
operand expressions, rejects volatile and atomic accesses and excludes
branches into the window. The first store must leave all input values
unchanged. Signed division applies the dividend sign to the remainder
and the XOR of the operand signs to the quotient.

The [division pairing pass](../../internal/ir/divmod.go) tries a single
loop for a byte conversion of `v % d` followed by `v /= d`, where
`v` is a private unsigned scalar and the constant divisor is 2 through
128. It saves the byte remainder and updates the quotient before the
remainder consumer, even when that consumer calls a function. An
intervening access to `v`, a control-flow boundary, inline assembly
or an escaped address prevents this move. The backend can then use
one shift-and-subtract loop with the remainder in R1. The compiler
prices the paired form with and without single-use value inlining.

A byte divided by `limit + 1` can still use hardware division when
`limit` is an unsigned byte. The divisor ranges from 1 to 256. A zero
low byte means 256, so the quotient is zero and the remainder is the
dividend. For `(v + 1) % (limit + 1)`, the promoted dividend can also
reach 256. For a direct byte assignment, the [counter
selector](../../internal/mcs51/counter.go) reduces `v` first and
increments the remainder. That sum can reach the divisor but cannot
exceed it, so an equality test handles the final wrap. Carry from
`limit + 1` bypasses division when the divisor is 256.

For `v = (v + 1) % 10`, if all stores constrain an unsigned byte
counter to 0 through 9, the increment can reach at most 10. A compare
and conditional clear implements the wrap. The arithmetic simplifier
also tries forwarding the converted increment in `++v; v %= 10;`
when the intermediate store is unobservable. Volatile and atomic
accesses keep their original reads and writes. A changing divisor can
drop below the counter, so a reset on overflow generally gives a
different result from remainder.

For a reset on overflow, `v = v < limit ? v + 1 : 0` tests the borrow
from `v - limit`. Clearing the accumulator preserves that borrow, so
the increment arm can add `v` with carry. The result goes straight
to the destination. This selection requires a private conditional
temporary with no other branch entering either arm or the join.

## Bit operations and register fields

The [peripheral selector](../../internal/mcs51/peripheral.go) follows a
single byte or bit through constant masks, shifts and conversions. For
each result bit it tracks the source position and the outputs for a
source zero and one. This represents a constant, a copied bit or an
inverted bit. Comparisons can use the same representation when just one
bit varies. Width changes apply at each conversion, including the final
byte store.

For example, `TCON |= 1 << 4` and `TCON = (1 << 4) | TCON` both select
`SETB TCON.4`. A test of `(TCON >> 4) & 1` can branch directly on that
bit. A register without bit addressing can use a bit of the accumulator
after a byte read. The selector keeps normal reads for GPIO port
updates because a read-modify-write instruction reads the latch instead
of the pins. Multiple volatile accesses stay separate.

Byte shifts can rotate through the shorter direction and mask off the
wrapped bits. A four-bit rotation uses `SWAP A`. Complementary shifts
of the same nonvolatile byte can share that rotation. Field insertion
from two volatile reads keeps their evaluation order. A variable mask
`1u << n` can use a rotate loop when the count is proven below eight
and only the low byte is needed.

## Load reuse with `restrict`

The [restricted load pass](../../internal/ir/restrict.go) tries a separate
linked image when a function reads the same address twice in one basic
block. A store through a different restricted parameter can leave the
first result available. In this example both pointers have the same
array base, but the store through `q` leaves the value read through `p`
unchanged.

```c
#include <stdint.h>

volatile uint8_t input, output;
uint8_t a[2];

uint8_t update(uint8_t *restrict p, uint8_t *restrict q) {
    uint8_t old = *p;
    *q = 7;
    return old + *p;
}

void main(void) {
    uint8_t x = input, i = x & 1;
    a[0] = x;
    a[1] = x + 13;
    output = update(a + i, a + (1 - i));
    output = a[0] ^ a[1];
}
```

[C11 6.7.3.1](https://www.sigbus.info/n1570#6.7.3.1) concerns accesses to
a modified object during one execution of a block. Two read-only pointers
may still alias. Only the outer pointer qualifiers in the function
definition establish parameter identities. The linked cache key includes
these identities and the access qualifiers. The pass resolves each reuse
before helper inlining so different calls never share load facts.

The pass follows private copies, array-relative offsets, full addresses
and arithmetic with independent offsets. A match requires the same
address computation, access type and index width. A store through the
same parameter invalidates all its loads. Unknown stores invalidate all
loads. Branches, calls and assembly barriers end reuse. A private copy
initialized once at entry can still identify a parameter inside a loop.
Volatile, atomic and peripheral reads are excluded. Local `restrict`
declarations do not establish new identities.

The [image test](../../internal/mcs51/restrict_test.go) checks both writes
over all byte inputs on the EFM8SB1 simulator. Without the qualifiers,
passing `a + i` twice must produce `old + 7` for the first write.
The size search compares complete images with and without reuse because
keeping a value live can increase register pressure.

## Call evaluation

Before placement, [one evaluator](../../internal/ir/path.go) follows known
control flow in the linked typed IR for constant calls, mixed-input
specialization and loop expansion. It stops at an unresolved branch.
A constant call must complete without runtime instructions. The other
two modes can emit runtime operations, reusing caller temporaries for
an inline call or assigning fresh ones on each loop iteration.

The [value model](../../internal/ir/evaluate.go) uses target arithmetic and tracks
initialized bytes by local object and offset. Symbolic pointers into
immutable CODE tables can supply known values, including fields of
constant configuration records. Fixed addresses, relocated payloads and
volatile accesses stay unknown. Calls stage changes in
private memory. Failure discards those changes. A caller whose modified
plan escapes keeps its original implementation. Pure scalar results can
be reused within one build. The evaluator budgets 200,000 units for
instructions and memory costs, with at most 24 nested calls and 8,192
temporaries per interpreted frame.

The [specializer](../../internal/ir/residual.go) can also substitute a short
known path into the caller, retaining runtime operands and ordered SFR
accesses. The compiler checks the rewritten IR and recomputes reachability
from main and interrupt handlers. For optional evaluation the normal
build compares complete linked images. A [compile-time assertion](../configuration.md)
or [metadata statement](../configuration.md#publishing-metadata)
excludes the original variant containing unresolved requirements.
The checked result becomes the baseline for a separate optional pass.
This lets unrelated functions benefit from loop expansion and retains the
source contributions of calls that supplied the initial plan.

The optional [loop pass](../../internal/ir/trace.go) uses literal arguments
shared by every caller of a helper, including offsets within a specialized
pointer base. It follows up to 512 IR instructions per helper and requires
a complete path to a return with every branch resolved. It can remove
loop counters while retaining runtime loads, calls and writes in order.
Only shorter IR bodies go into the linked size comparison. When the
original image spills globals, the expanded variant keeps the original
DATA budget for globals. This prevents smaller frames from making room for
a large array at the expense of frequently accessed scalars.

### Loops over constant tables

[Table specialization](../../internal/ir/tableloops.go) uses the known-bit
analysis below to follow immutable CODE data through wrappers. It keeps
separate copies of the outer loop for successive cursor positions.
For example, `printf("x=%c", ch)` can resolve the format dispatch while
leaving calls to `putchar`, the runtime character and error exits in place.
The pass has no knowledge of the formatting library.

The trial considers nonrecursive helpers of up to 2,048 IR instructions
with a table of at most 64 bytes. It bounds expansion to 65,536 combined
instructions and temporaries per helper. The last copy still loops. If
analysis reaches it, the compiler keeps the original body. Otherwise it
removes dead branches and checks the resulting IR.

The backend estimates each helper’s machine-code size by emitting the
original and fully expanded programs with the same placement strategy,
register allocation and outlining. It tries one set of helpers whose
bodies do not grow and a second set allowing up to 50% growth per helper.
Small increases can save space elsewhere through shared code or removal
of tables. This lets `printf` specialize format dispatch while `puts`
keeps its loop for long messages. If either estimate fails, the full
expansion remains a candidate. The search compares complete linked images
against the original, including startup, tables and stack reservations.

Each subset recomputes caller facts because keeping a loop can change
which arguments are known. The linked cache key includes every candidate
so a table edit invalidates instructions derived from its bytes.

## Partially known integers

The [known-bit pass](../../internal/ir/joins.go) follows both sides of a runtime
branch. At a join it keeps only bits that agree on every incoming path.
For example, if a branch assigns either `0x1234` or `0x12ab` to an unsigned
16-bit local, a subsequent write of its high byte can use the immediate
`0x12`. The low byte still depends on the branch. Loop back edges can
invalidate a proof, so rewriting waits until the facts stabilize.
For unsigned comparisons, setting all unknown bits to zero or one gives
lower and upper bounds. For example, an unsigned width initialized to
zero cannot enter a loop guarded by `width > n` for unsigned `n`, even
if the loop body changes the width.

[Integer operations](../../internal/ir/bits.go) propagate known zeros and ones
through conversions, masks, shifts, addition and subtraction. The operand
bit widths bound the high bits of a product. An equality test or unsigned
upper bound can constrain a later read of the same scalar, including
a read in a switch case. Calls invalidate these facts for globals.
A condition is true if any bit is known to be set. A comparison for equality is false
if even one bit must differ. Callees inherit only argument bits shared
by all reachable calls. Threaded builds compare unconstrained inputs with a
candidate that propagates arguments into functions without thread copies.
It also folds calls to the scheduler's `thrd_current()` inside a known
slot. Interrupt handlers can run in any slot.

[Struct field propagation](../../internal/ir/fields.go) follows addresses
of global structs through constant offsets, private scalar slots and calls.
When all paths agree on a member and the access type matches, the compiler
can use a direct load or store. It can also replace a read with the startup
value if every store preserves that value across all threads and interrupt
handlers. An unresolved indirect store blocks constant folding for all
members. Explicitly volatile reads remain observable. Both searches compare
the resulting linked image with the original candidate.

[Loop rewrites](../../internal/ir/loop_values.go) move generated floating-point
conversions of immutable parameters ahead of counted loops. Matching
conversions share one private value. A comparison stored into a private
byte and immediately tested can branch directly, setting the byte to zero
before the test and to one on the true path. The ordinary code remains a
candidate because longer live ranges can increase frame pressure.

For `x + y < z` with three unsigned bytes promoted to integers, a carry
from the low-byte sum proves the comparison false. On the other path
carry is clear, so the 8051 can use `SUBB` on the low bytes directly.

A reverse traversal starts with unknown inputs and intersects the known
bits at every reachable integer return. Callers can use the result to
remove impossible branches. For example, a UART hook that returns an
unsigned byte promoted to `int` cannot return `EOF`. The call still runs
even if its result becomes constant or unused.

[Unused results](../../internal/ir/results.go) are checked in caller-first
order. When every call discards a result, a forwarding wrapper can drop
its own return expression and expose the same opportunity in its callee.
The compiler follows observable operations back through temporary
definitions and [reaching stores](../../internal/ir/reaching.go). This
keeps calls and volatile reads while removing private counters used only
to compute a discarded result. Recursive and speed-profiled functions
retain their return conventions.

The pass skips recursive bodies and tracks local
storage only for private, nonvolatile scalars whose addresses cannot escape.
Folding an expression containing a volatile read preserves the read.

When the pass changes the IR, the compiler tries one extra linked image
and keeps the smaller result. This optimization runs after compile-time
requirements have been checked.

## State machines and switch dispatch

A branch into a shared test can carry more information than the join.
For example, a yield path clears a flag and a resume path enters the
test with the flag set. The known-bit pass evaluates short, side-effect-free
integer predicates using each incoming jump's facts. It redirects a jump
only after the loop facts stabilize, then repeats the analysis to simplify
the remaining paths.

[State encoding](../../internal/ir/states.go) follows copies between
private 16-bit integer slots, including the saved selector of a switch.
Literal assignments, equality comparisons and zero tests allow a common
byte encoding with zero preserved. The compiler includes initial values
and case constants in the set, even for cases that might never execute.
It keeps the ordinary representation for volatile or address-exposed
storage, observable arithmetic and sets with more than 256 values.
The map's `StateValues` arrays give the source value at each byte index.
The HTML memory map shows the encoding, and annotated stores and tests
identify the original state.

For a runtime selector, [dispatch narrowing](../../internal/ir/dispatch.go)
can subtract the lowest case in unsigned arithmetic and test the high
byte once. The low byte then distinguishes cases within a 256-value
window. Out-of-range inputs follow the same miss path as the original
comparisons. [Jump tables](../../internal/mcs51/tables.go) compete with
comparison chains after linking, including switches that return on a miss.
The compiler compares complete images so a short chain can win even
when a table is possible. If the dispatch jump already carries the
selector in A, the table sequence can borrow DPL to triple the index
before loading the table base. This also covers masked byte selectors.

## Names and numeric identities

The linker [interns identifiers](../../internal/ir/names.go) across
translation units after resolving linkage. A program owns its canonical
spellings. Equality always uses string contents, including for names
introduced later by inlining and storage lifting.

[IR operations](../../internal/ir/operation.go) and allocated
[memory spaces](../../internal/place/space.go) use small integer values
in memory and text names in JSON. The placement solver has an explicit
preference order. Lexical order breaks ties when sorting occupied regions.

Frame allocation resolves call edges to indices in the current function
slice. The traversal preserves call order for equal-depth stack paths.
[Bound propagation](../../internal/mcs51/bounds.go) assigns each eligible
object, argument and return value a slot shared by all its producers.
Slot zero discards excluded stores and represents an unknown input. A
known bound of zero has its own slot. These indices are valid for one
candidate. Persistent summaries identify dependencies by name and value.

The [outliner](../../internal/mcs51/outline.go) binds branch targets
to numeric IDs across its passes. It assigns IDs to new helpers and
renamed locals, then recomputes positions and incoming edges on each
pass. Both edge analysis and encoding read the same binding.
The [scheduler](../../internal/mcs51/schedule.go) packs
encodings of up to three bytes into a 32-bit ID, with a leading bit
to preserve zero bytes. Longer keys receive separate IDs for each run.

Optimization candidates can share instruction slices. Clone the body
before the first edit and copy any operand slices that will change.
The assembler also shares single-byte operands across instructions
and builds. Replace the slice when patching a table or literal.
[Uncommon payloads](../../internal/ir/ir.go) such as inline assembly and
trap messages are immutable. Replacing a payload keeps other candidates
intact. The [inliner](../../internal/mcs51/inline.go) reuses a group of
expansions only when the input caller and every callee body match in
order. Each trial owns its mapping of source positions in `main`.

## Build cache

The [cache](../firmware.md#build-cache) operates on preprocessed source units.
A complete hit skips parsing and optimization. An HTML build saves
row annotations alongside the image, preserving the identity of shared
optimization notes. Even on an exact hit the current preprocessor supplies
the original source buffers, macro spellings and physical line mappings.
A plain image without annotations cannot answer an HTML request directly.
On a miss, djnz51 parses and links all units before considering reuse.

Threaded builds reuse only complete images. The key includes the scheduler
source, thread count and switch mode. A miss runs the threaded search,
including frame sharing and stack reservation, with fresh placement data.

* A second key covers the project and the whole linked program. Stable
  instruction indices replace line numbers during optimization. A cached
  index for each listing row lets djnz51 apply the current source lines even
  when a line splits or code from another file gets inlined. Diagnostics
  use the original source coordinates.
* The linked key also zeroes CODE table payloads. Names, lengths, order
  and the effects of literal merging remain visible. Evaluation runs before
  reuse and the key includes the rewritten IR, so changing a folded table
  lookup invalidates the affected code. Before updating an image, djnz51
  checks table labels, flash
  bounds, disjointness, original bytes and listing rows. It regenerates
  the affected rows and keeps the map. A table eliminated during
  optimization has no linked address. Its payload must match exactly
  for the template to be reused.
* During inlining search, workers share instruction selections keyed by
  typed function IR, speed hint, memory spaces and volatility.
  DATA addresses bind by name during emission. Other addresses stay in
  the key because a selection can capture a bit or peripheral location.
  [Frame templates](../../internal/mcs51/memo.go) also depend on leaf
  status and imported bounds for loads, arguments and call results.
  Workers can relocate a template if its frame bytes are distinct from
  registers and literal indices. Relocation adjusts frame slots, local
  and parameter addresses, scratch space and the caller storage that
  must survive a call. It preserves registers and literal references.
  Promotion computes the incoming register map for the current candidate.
  The plans contain Go emitters and live for one build. The project
  record keeps a bitmap of successful instruction window starts for
  each selection key. This bitmap excludes source reference numbers so
  inserting IR in an earlier function leaves later matches intact. The
  in-memory emitter key includes those numbers because a window can
  emit instructions from several different source lines. On a match the selector skips failed starts and
  rebuilds the successful emitters in order. This preserves dependencies
  between adjacent indexed stores. Frame calculation and lowering share
  byte demand when imported bounds and pointer spaces agree. Scheduling
  and speed trials can share these plans under the same arithmetic mode.
  Unchanged functions share immutable summaries of their typed IR, call
  edges and named operands across survey and scheduling trials. The first
  instruction locates a possible match. Reuse also requires matching slice
  identities, lengths and function attributes. Each candidate still
  solves placement and stack depth for its own call graph. When the
  ordinary frames leave too little stack space, the allocator resets
  the vertices and retries with overlapping frames on the same edges.
  Only the selected layout needs per-function address and frame maps.
* [Lowered functions](../../internal/mcs51/lowering.go) can share machine
  instructions within an invocation. Reuse requires the same selection
  plan and absolute frame, matching object addresses and storage spaces,
  and the same callee parameter locations and borrowing choices. Each
  trial gets private nodes with register operands already shortened.
  Passes that change an operand replace its slice. Functions with shift
  accounting, optimization markers, speed regions or inline assembly
  use the full emitter. Register promotion and scheduling share the
  incoming register masks for this placement. A different caller can
  change those masks even for identical machine instructions.
  A bank window can reuse scheduled instructions when only the store
  sequence changes. Changing object order, bank slots, arithmetic mode
  or promotion ranking requires another allocation. Each link gets
  private instruction streams and interrupt metadata. If the operands
  allow a size-only link, scheduled page refinement can set its size
  threshold without formatting a listing or building the image map.
  The chosen order still goes through a complete link.
* [Assembly scratch storage](../../internal/mcs51/buffers.go) belongs to the
  build. Workers return cleared node arrays, page layouts and move graphs
  after their last reader finishes. Size classes separate helper streams
  from whole programs. The largest emission so far in a build helps size
  the initial array for subsequent trials. It only affects capacity.
  The shared free list targets at most 256 MiB of
  idle storage or one eighth of the Go memory limit, whichever is smaller.
  This estimate excludes active trials and the rest of the Go heap.
* Each selection shares immutable source label names across trials.
  [Register passes](../../internal/mcs51/reglabels.go) bind references
  once per candidate. A branch rewrite can remove an edge or copy an
  existing destination together with its ID. Introducing a new target
  requires rebinding. After compaction the passes refresh positions and
  incoming edges before querying them. Copy propagation uses these IDs
  for joins and arithmetic helper extraction uses them for reference
  counts. The IDs expire before outlining and page layout
  reuse the same node field. Register, frame and carry liveness propagate
  changes from branches whose destinations require additional live bits.
* After promotion, [register cleanup](../../internal/mcs51/cleanup.go)
  remembers functions that a complete branch, forwarding and peephole
  sweep left unchanged. Each trial still computes register assignments
  across callers. Reuse requires the same instructions, operands, local
  branch destinations, live register masks and relevant target settings.
  Returns must isolate the body on both sides, with all branches internal.
  The sweep keeps the entry, calls, address references and a return in
  place so other functions still see the same targets. The original body
  supplies the current trial's source locations and optimization notes.
  This cache lasts for one build.
* [Unsigned bounds](../../internal/mcs51/facts.go) have a separate
  persistent key. It covers the operations the analysis observes and
  the imported bounds for loads, arguments and call results. A change
  that produces the same exported bounds leaves those inputs unchanged
  for callers. Alias restrictions still apply at the point of use.
* [Exclusion rounds](../../internal/mcs51/round.go) compare alternative
  inlining choices. Replay requires the same optimized program, search
  options, retained helpers, ordered alternatives, sampling mode and
  incumbent size and flash fit. Sampled follow-up rounds also check
  whether the incumbent leaves enough flash above its last byte.
  Source IDs and the payload bytes of opaque inline assembly
  do not affect that comparison. Assembly widths, relocations, bindings
  and clobbers do. A round that found no improvement can skip every
  alternative. Otherwise the winner is rebuilt with current inputs,
  including its ordinary-stack retry. A staged first round also needs
  the cached runner-up decision. If either entry is missing, the
  compiler evaluates the round again.
* When a placement fails because the frames alone exceed direct RAM,
  the compiler remembers [call paths](../../internal/mcs51/pressurepath.go)
  that required the most storage. Other candidates and later builds
  check those paths before selecting instructions for every function.
  Each edge must still exist. The allocator recomputes each caller's
  live prefix and the last frame's size with current bounds and storage
  assignments. It sums the foreground and the largest path per interrupt
  priority. Only a proven overflow with required DATA and register banks
  can reject a placement. A stale path simply misses this shortcut.
* Ordinary single-bank survey links can reuse a size and flash-fit
  decision [before register optimization](../../internal/mcs51/registerkey.go).
  This requires matching frame and liveness inputs, return registers,
  interrupt policy, helper eligibility and lowered code. It excludes
  promotion, scheduling, bank changes and relocations. At this point
  only immediate additions and direct stores outside bank zero allow
  renaming. Preserve equality across destinations, special constants
  and values that forwarding can expose. A loss against a size limit
  applies only to that limit or a tighter one. The finalist is linked
  again with the current literals and source references.
* An ordinary single-bank inlining trial with register promotion can
  reuse a lower bound before allocation. Its key also includes stack
  space, promotion priorities, parameter locations and borrowing for
  the accumulator calling convention. Direct stores keep literal values.
  Immediate additions can be renamed if their equality relationships
  and special values are preserved. If register forwarding introduces
  an addition outside the fixed set of literals, the compiler discards
  the bound. A hit can reject a challenger only when it cannot beat a
  fitting incumbent, including the allowance for ties and runner-up
  choices. The cache supplies no bytes for the winning image.
* A previous round winner can move to the front of the work queue.
  Source order still breaks ties. Before outlining, a matching
  [assembly cost bound](../../internal/mcs51/score.go) can rule out a
  candidate against an image that fits. Both register and assembly keys
  record which instructions and labels must stay local to a speed region.
  This preserves the boundaries for helper extraction and tail sharing.
  For selected immediate operands
  only equality affects sharing. The key preserves equality within each
  opcode and destination, treating the stack pointer byte specially.
  A collision usually forces a fresh search. When exactly two identical
  two-byte register loads occur, the compiler checks whether they can
  belong to a common run. To rule out a match, the following opcodes
  must differ and a backwards scan must encounter different opcodes
  before matching two preceding bytes.
  Even with the loads, that leaves at most three matching bytes. A new
  shared call replacing a neighbour would itself require an identical
  sequence at both sites. Unknown cases keep the equality dependency.
  Registers stay literal throughout this check. Changing one function's
  register assignments can change sharing with another function.
  For signed comparisons, two equal immediate additions following
  immediate XORs can share at most four bytes when the preceding opcodes
  differ and the forward carry branches must include different fallthrough
  opcodes. Two sites of that length cannot pay for a helper. The cache
  can price those additions independently.
* The initial inlining pass caches substitutions within a budget equal
  to the input program's IR instruction count. A worker can reuse a
  substitution when the call site and callee body both match the cached
  versions. A single-site helper remembers the index of its caller.
  If that caller is inlined, the index chain leads to its current owner.
  Function indices stay stable until the final compaction.
  Single-use helpers with the same current owner share an expansion
  pass even when visits to other callers intervene. Apply pending edits
  before moving their owner or expanding a call they introduce.
  A prefix sum maps old PCs to final positions,
  including calls that disappear entirely. The pass assigns temporaries
  and storage in definition order and emits code in call-site order.
  Once a worker makes a private copy of a caller it can splice
  more helpers into that copy. Each alternative builds its own source
  mapping.
* For images above 2 KiB the page optimizer tries permutations to make
  more transfers fit in two bytes. After inlining and register bank
  selection, the ordinary search shifts the estimated page boundaries by
  up to eight bytes in either direction. Each search starts from the original
  order. The compiler checks branch widths at the real addresses and
  keeps the original layout unless a smaller image wins. No padding is
  added. The cache records the winning permutations as runs of
  consecutive nodes. Ordinary placement and the final searches for
  bank selection and instruction scheduling have distinct keys. This
  prevents a late improvement from changing the earlier inlining search.
  If an ordinary layout measured during this build misses the size gate
  for refinement, the final search can replay that layout directly.
  Each key preserves origins, labels, targets, data boundaries and transfer
  forms. Within an uninterrupted run of fixed instructions, individual
  widths can change if the instruction count and total size stay the same.
  For example, a one-byte register load and a two-byte subtraction may
  become a two-byte load and a one-byte register subtraction. A switch
  comparison with a zero displacement falls through on both paths and
  is eligible for replay. Other raw displacements
  disable replay. An optional inlining trial can skip assembly when its
  recorded size cannot beat a fitting image, accounting for source-order
  ties. Otherwise djnz51 checks the permutation, repeats branch relaxation and
  local retries, encodes the current instructions and verifies the size.
  Unsupported forms or failed checks fall back to the search.
  Packed orders bind branch and table references to numeric symbols
  in the validated seed. Each permutation keeps its definition indices
  and instruction addresses together through clustering and local
  retries. The final expanded image publishes the named address map.
  Within each permutation, branch expansion updates addresses starting
  at the first widened instruction. Transfers with both endpoints before
  that point remain valid unless they use a detour through another jump.
* On a layout miss the compiler rebuilds the routine graph. The score
  compares the page of the return PC with the
  page of the destination. Each routine stores its local offset and
  the other endpoint for each incident transfer. Direction is immaterial
  to this comparison. For routines smaller than one page with many
  transfers, a cumulative count at each byte offset indexes the sorted
  endpoints. When a swap spans one page boundary, two lookups per
  routine select exactly the endpoints that cross it. The search checks
  all incident edges for larger moves.
  The final assembler still checks each actual transfer.
  Both starting orders get a full evaluation. The original order and
  the order with helpers near their callers are relaxed once at real
  addresses. All bias trials share these read-only orders and their
  symbol positions. Each trial keeps its own scratch space for changed
  orders and still clusters the helper order even when it starts larger.
  In each order, labels identify fixed positions while branch widths
  change. The assembler publishes symbol addresses once the widths
  stabilize. Relaxation only increases widths, so a challenger can stop
  once it reaches the best size. Ties keep the incumbent.

Page search scores runs of fixed instructions and untargeted source
markers by their combined width. Markers immediately before a branch
travel with that instruction and reappear at its final PC. The original
instructions supply the final encoding and listing. The packing buffer
holds the validated initial addresses until all ordering trials finish.
A winning initial order copies its labels before the buffer returns to
the pool.

[Page permutations](../../internal/mcs51/pageorder.go) move compact,
pointer-free records. Each record indexes its starting order for the
original operands, labels and source information. Packed streams of at
most 65,535 nodes supply 16-bit label IDs directly. Other streams bind
names to numeric IDs once per starting order. Each permutation rebuilds
the ID-to-position table while computing addresses. Routine clustering
uses the same IDs to find the routine owning each call target. Each
trial runs the assembler's branch relaxation and validates the operands
that depend on the new addresses. Clustering, helper placement and
short-call retries read PCs from the last relaxation. Helper placement
counts calls by return page and keeps only the earliest eligible gap per
page, preserving ties. Monotone instruction addresses establish disjointness
directly. Backward origins require a separate overlap check.

Workers share complete layouts within each build. Shared memo tables
evict generations on estimated byte budgets. Worker counts
depend on program size, GOMAXPROCS and the Go runtime memory limit.
These are working-set estimates, not a hard bound on resident memory.
Nested searches always run on their caller. When the worker pool is
full, a search with unclaimed trials can also take on workers as other
searches finish. Candidate indices still determine tie order.

The project record stores complete layouts first, followed by search hints,
scores and function bounds. The most recent
build's scores take priority over older scores with distinct keys.
Retaining these scores lets an edit reuse work even when an intervening
build took a different search path.
Only whole records are written within the 128 MiB entry budget. A missing
decision causes the compiler to rerun that part of the search.

Run `go test -race ./internal/mcs51 -run 'Cache|Memo|Incremental'` to check
invalidation, concurrent writes, corruption recovery and equivalence.
The tests use temporary directories and an internal uncached path.

## Inferring read-only arrays

After pointer specialization and interrupt sharing analysis,
`promoteTables` checks initialized arrays for indexed loads only.
It excludes addresses referenced by initializers, pointer bases passed
to calls, explicit RAM constraints, volatile accesses and thread builds.
`placeConstants` rewrites eligible loads and retains pointer relocations.
Test both an indexed read and an escaping or written table. Include
startup and the CODE payload in flash measurements.

## Whole-program size search

Threaded programs compare independent IR variants within the build's
worker and memory budgets. Workers share immutable function summaries,
including register exclusions. Ties follow the original variant order.
Once a fitting image exists, a later alternative can stop linking when
its instruction bytes reach that size. Branch relaxation can only add
bytes. Both the ordinary and outlined layouts get their own check.

[Literal pooling](../../internal/ir/literal_pool.go) collects the bases
reaching each formal during pointer resolution, including calls through
wrappers. A candidate needs a byte load inside a loop and at least two
distinct CODE bases. Materializing the pointer as an address or writing
through it excludes that formal. The compiler considers larger groups
first and assigns each literal to at most one table. The complete group
must fit in 255 bytes so a one-past offset still fits in a byte.

For groups that fit, the backend tries peeling the individual readers
before constant evaluation can erase their original loops. It measures
all eligible groups together using one fixed placement strategy for the
original bodies and the expansions. A group keeps separate readers if
every expansion succeeds and their combined machine-code size is smaller
than the smallest original reader, a proxy for one shared loop. Ties
and missing measurements favor pooling. This local estimate excludes
call sites and literal data.

The frontend reuses the syntax trees to lower the selected representation.
Eligible readers of larger groups or named CODE tables can take a full
address. If rebasing fails, the verified specialized program remains
available. Only one representation enters the size search.

[Pointer analysis](../../internal/mcs51/provenance.go) treats full pointer
parameters as nodes in the assignment graph. It joins the spaces of all
incoming arguments after placement and propagates them through copies
and pointer arithmetic. Unknown values require all spaces. A CODE-only
load consumes the two address bytes even on a target with a separate tag.

[Variadic loads](../../internal/mcs51/variadic.go) use the union of the
address spaces holding argument packs. For a pointer fetched by `va_arg`,
the backend traces constant cursor advances through private scalar copies
and calls to identify the corresponding pack field. Each incoming pack
contributes its own possible pointee space. Unknown stores, unsupported
expressions or an exhausted search budget leave the generic access in place.

A repeated cursor update can keep its own high byte live. After placement,
[byte demand](../../internal/mcs51/demand.go) tries low-byte stores for
private cursors dereferenced in internal RAM or single-page XDATA. It keeps
the narrower arithmetic only when every read needs just the low byte.
The frame reservation and parameter representation retain their C widths.

[Definition sharing](../../internal/ir/share.go) competes with the ordinary
linked image after evaluation and before register allocation. It groups
equal CODE tables used only for indexed reads, excluding fixed addresses,
relocations and pointer bases. Table equivalence participates in the
linked cache key so a payload edit can separate a merged pair.

Compare internal helpers from callees to callers within one entry point.
Normalize source positions and private scalar slots while retaining linked
storage identities and callback selectors. Keep recursive frames, aggregate
frames, assembly, hot functions and speed regions separate. The shared
candidate can change call depth. Compare stack usage as well as flash in
the [two-unit benchmark](../../benchmarks/header). Build both C files
with one of `-DMASK`, `-DPOLL`, `-DLOOP` or `-DLOOKUP`. Add
`-DINLINE_LINKAGE` to check the external inline variant.

[Inline definitions](../../internal/ir/shared_definition.go) have one
identity across units when they supply external linkage. Resolve ordinary
C definitions first, including later `extern` declarations. If any bodies
are inline-only, replay checking on the same syntax trees with the selected
linkage. Only the first matching definition contributes storage and code.
Check repeated objects before pruning. For fallback functions, combine
references recorded during name resolution with reachable functions and
callback targets. Dead code can still require a definition under C11
6.9p5. Exclude operands of constant `sizeof` and `_Alignof` expressions.
Compare [definition tokens](../compiler.md#when-definitions-must-match)
as well as lowered bodies, storage and callback bindings. Each duplicate
has scratch storage for comparison. The optimizer can still specialize a
function for different pointer bases or interrupt contexts.

A separate candidate joins single-use straight-line helpers to their
callers. These include static helpers with arguments, inline definitions,
simple conversions and specialized array readers. The same candidate
can include ordinary functions from other translation units that compute
a multi-byte result from scalar arguments, constants and private locals.
This lets the caller use intermediate values directly and saves the
register moves needed to pass a wide result. Function-level hot annotations
preserve the call boundaries for this pass even at `-speed=0`, so profile
collection and speed selection agree on the baseline image.

After joining, a load
from a private local or a fixed array element can reuse a value stored
earlier in the same block. This can remove an entire temporary array.
Forwarding can cross calls when the local's address cannot escape.
A subsequent inline expansion may introduce branches between the store
and the load. The compiler [repairs temporary lifetimes](#register-and-helper-allocation)
after expanding nested calls and before verifying the candidate.

For large programs, [staged search](../../internal/mcs51/survey.go)
compares linked probes of whole-program rewrites before doing the
expensive inlining and storage search. The best probe and at most one
runner-up within 32 occupied bytes with the same flash fit receive the
full search. The two searches can run concurrently on the same worker
pool. They share a read-only index of function summaries, checking the
original instruction slices and function attributes before reuse. Each
chooses its own inlining, placement and scheduling. A tie after
scheduling keeps the initial winner. This applies
from 2,048 IR instructions and 16 single-site parameterless void helpers,
excluding recursive and speed-directed programs. A register allocation
probe on the unexpanded program supplies the DATA budget for loop
expansion. The winner must still satisfy any pointer narrowing assumptions.

With four or more rewrite families, the initial survey first links a
folded, inlined version of each. Families more than 128 occupied bytes
behind the leader defer their loop, pointer and storage combinations.
Failed probes and table specializations remain eligible. The survey
restores deferred families if the shortlist fails to fit or the
unevaluated program wins.

For several statement-level speed choices, independent screening links
can run in parallel. The compiler ranks them in source order on ties.
Screening, scheduled ranking and the size search share evaluated IR and
whole-program rewrites for the same ordered edits within a build.

The baseline supplies up to two finalist families and their DATA limits.
Each keeps the loop forms within 32 bytes of its best probe with the same
flash fit. Trials reprice these forms on the edited IR, recomputing
pointer widths, placement and flash fit. The original family and loop
order resolves ties. A changed family list, missing loop rewrite, failed
finalist or change of more than 32 bytes from the baseline probe triggers
a wider search. Two finalists must also remain within 32 bytes of each other.
That search can defer families more than 128 bytes behind the baseline,
restoring them if the leading probe also falls outside the window or the
finished image fails to fit. These heuristics can miss a smaller image
when a deferred combination would change the ranking. The shortlist
lasts for one region search.

Before trying a sequence of changes with a limited first region, the
compiler checks that first estimate with scheduled code and ranked
register promotion. It reapplies the winning program and loop rewrites
to the edited IR, using the baseline DATA limit, surviving functions and
stack choices. A predicted budget overrun triggers a new ranking.
Only fully linked images determine the actual speed gain and budget
charge. These links recompute placement, pointer width and register
allocation for the current program.

Region trials share assembly cost bounds and survey results within a
build. The compiler checks completed trials first, then the saved project
record. Survey links can compare validated page layouts using the byte
count and highest occupied address. Only the finalists need images and
listings. RAM addresses are known after placement. From the last vector
or trial origin onward the image is contiguous, so a fixed CODE range
there acts as a lower flash limit. Earlier reservations can fall in gaps
and require a full link, as do CODE pointer relocations and semihost
breakpoints. After placement, register optimization and interrupt
trimming, a survey probe can reuse a successful link's size and flash fit.
Its key includes the assembly score dependencies, flash capacity and
fixed CODE ranges. The compiler rebuilds
each selected probe with the current operands and source references
and checks its size and fit before the exclusion search.

After an upper stack wins a survey comparison, the search tries that
placement first. The lower stack must still link and spill before the
upper stack can win. After validating the initial order, the survey can
skip page permutations when even the shortest encoding of every branch
and call would exceed the upper stack's size. Each switch representation
and outlining convention gets its own check. Ties retain the lower stack.
If the incumbent overflows or the flash limits differ, the cutoff also
preserves any image that could fit either profile. The cache keeps these
bounds separate from exact probe scores. If borrowing arguments could
change stack eligibility, the search repeats the lower comparison without
a cutoff.

A probe can underestimate how much a different variant would improve.
If staging fails or the result exceeds flash, the compiler retries the
broader search and keeps the better image. This policy depends only on
the program and target. Cache history and worker count cannot select a
different search policy.

When [ranking speed edits](../../internal/mcs51/speed.go), the compiler
keeps the linked output of the leading option. Its first budget check
uses that image because the baseline is unchanged. Once the compiler
accepts an edit, it relinks each combination to account for changes
in sharing and placement.

For parameterless void helpers, the search starts with all eligible
single-use helpers inlined and
tries retaining each helper separately. If retaining one improves the
best linked image, the compiler keeps that call and tries retaining
each remaining helper in turn. The search stops when another round
cannot improve the result. This greedy search can miss a pair of
helpers that only saves space when retained together.

With N eligible helpers the first round has N + 1 choices and subsequent
rounds have at most N − 1, N − 2 and so on. The search indexes eligible
calls once and reuses that index across exclusions. Each choice can
require placing and linking the whole program. Ordinary trials with reserved
helper stack space can compare validated page layouts for both calling
conventions without encoding an image or listing. Each layout can stop
after validation if even the shortest legal transfers cannot improve
the result. The compiler links the winner with the current operands and
checks its size and flash fit. A mismatch repeats the round with full
links. Grouping decisions that need the highest address use a full image.

In unprofiled rounds with at least 64 eligible helpers remaining,
the compiler [groups leaf helpers](../../internal/mcs51/sample.go) by caller,
operation sequence and temporary types. For groups of at least 24 it
tests the first and last helpers in declaration order and divides the
interior into ten contiguous groups of nearly equal size. A PCG generator
uses the [inlining seed](../firmware.md#inlining-seed) to pick one helper
from each. Restarting the generator for each
family keeps the positions independent of map iteration, worker order
and edits to constants. The varying gaps reduce the risk of sampling
the same position in each cycle of a repeating pattern.
It tests all other helpers, including those with calls, assembly, atomic
operations or speed regions. Sampling applies to the staged search and
its fully optimized fallback, including later rounds on either search
path. Profile-guided and hot-function trials test all alternatives.

Full inlining sets the first round's baseline. Later rounds use the
previous winner and treat every remaining helper as an exclusion.
The search can skip the rest only if the baseline wins, leaves at least
32 bytes of flash above the image and beats every tested exclusion by
more than two bytes. A failed placement or a close result triggers the
remaining trials in the same round. Ties still follow source order.
This heuristic can miss a smaller image because constants, sharing and
page boundaries can affect individual helpers differently.

When the primary staged search has at least 24 choices and no such
family sample, it screens short helpers before placement. Keeping a
single-use helper separate usually adds a call and return. A helper
with fewer than 32 IR instructions and one final return enters the
sample unless it ends in a potential tail call or contains assembly,
atomic operations or speed regions. The inlining seed selects one
helper from each consecutive group of four eligible helpers, including
a partial final group. All other choices and the fully inlined baseline
remain eligible for exact comparison. Only the selected trials compete
for the winner and runner-up. This can miss savings from register
allocation, outlining or page layout. Screening requires a fitting
incumbent with at least 32 bytes of headroom, no fixed CODE ranges
and no profile. The round cache key includes the selected indices.

In a staged search, a second helper within two bytes of the winning
first exclusion can seed an alternative path. Ties follow source order.
If the greedy path already retains that helper, the search stops there.
Otherwise the compiler substitutes the runner-up for the first exclusion,
replays the remaining exclusions and takes the best prefix. It tries
one more round from that prefix. Both paths go through placement,
pointer validation and scheduling before comparing complete images.
An equal size preserves the greedy result.

The [worker budget](../../internal/mcs51/budget.go) is shared across a
build. Go's available parallelism, the program's IR instruction count
and the runtime memory limit determine how many workers can run together.
The planner budgets 75% of detected physical RAM, or 8 GiB if detection
fails. Linux also checks for a smaller memory limit at the cgroup mount.
A lower `GOMEMLIMIT` takes precedence. This budget controls worker
admission without setting the Go heap limit. Half the estimate is
reserved for shared data and garbage collection. Limits below 1536 MiB
increase the per-worker estimate for additional collector headroom.
The planner does not enforce a hard limit on process memory.

Independent survey variants, inlining choices, calling conventions,
outlining strategies, page layouts and constant-argument specializations
can run concurrently. The [splitter](../../internal/ir/split.go) groups
call sites in source order. Each worker builds, verifies and prices its
own specialization. Nested trials borrow idle workers and run locally
when the budget is full. Each inlining round finishes before the next
one starts because its winner determines the remaining choices.
The winner's verification link and ordinary stack trial can overlap.
Register bank assignments compete in increasing RAM cost order, even
when their links finish out of order. A bank window trial can start as
soon as scheduling supplies its private instruction stream. It shares
the placement and register allocation of the original trial.
When a second inlining path qualifies for refinement, each path owns
its linked image and the primary path wins ties.

A fitting image wins over an overflowing one. Occupied bytes and source
order determine the winner among peers. The search uses direct RAM for
the stack when space permits and tries upper IDATA under pressure.
It retries a winning choice without the extra reservation for nested
helpers, preferring less stack on a size tie. Fixed placement experiments
skip the additional search.

[Scalar forwarding](../../internal/ir/forward_scalar.go) removes private
slots when a same-typed temporary reaches each read within a basic block.
Immediate call results are forwarded before inlining decisions. For
other scalars, the compiler compares linked images on the chosen call
graph, pricing spilled slots separately from the full set.

[Automatic storage](../../internal/mcs51/overlay.go) uses the original
call graph and local declarations even when placement lifts locals out
of DATA frames. Within a placement candidate, each spill adds whole
objects. Object widths, volatility, union membership and scalar bounds
stay valid across these retries. The planner recomputes lifetimes for
the function gaining objects and reuses the others, including the calls
through which a descendant may run while each object is live. The call
graph stores direct edges. The planner computes descendant call sites only for owners
that need them and counts each site once even if several paths reach the
same descendant. An indexed load following an indexed store can trigger
whole-program write analysis. Scalar frame slots retain their block-level
sharing.

If the call path still exceeds direct RAM after ordinary spills, the
[allocator](../../internal/mcs51/pressure.go) moves private scalar
parameter copies into the placement solver one function at a time.
It tries callers before leaves so a nested call can reuse the incoming
slots. Arguments still arrive in registers or DATA. When a single entry
store consumes the argument before any branch target, its DATA bytes
join the temporary pool after that store. The saved copy can live in
DATA, IDATA or XDATA for as long as the function needs it.

Aggregates and spilled locals are live at every access and on paths from
an access to a subsequent read. Backward propagation stops at a matching
store to the same member, byte offset and width. For a proven match at
a variable index, [walk back](../../internal/mcs51/index_lifetime.go)
from the read to the store along just the paths reaching the read.
A conservative bit covers unknown indices and excess cells.

[Value numbering](../../internal/ir/available.go) intersects available
definitions at forward control-flow joins. A back edge resets the facts
at its target. Calls invalidate the names written by the callee or any
descendant. Indirect stores and inline assembly invalidate memory facts.
Volatile operations can constrain lifetimes but cannot be eliminated.
A repeated nonvolatile CODE lookup can reuse the first read across
a branch when the table, index value, width and result type agree.
The compiler prices a separate candidate that reuses indexed values and
expensive arithmetic, repairing temporary lifetimes before placement.
This comparison includes any extra register pressure or frame storage.

[Pointer capture analysis](../../internal/mcs51/escape.go) works backward
from uses such as returns, global stores and inline assembly. It follows
copies through private local variables and consults the corresponding
parameter of each callee. An escaping address extends the lifetime to
the entire activation. A dereference of a specialized base in another
function counts as an access at each call site that can reach it.

For each descendant, the allocator checks every call site that can
reach it. Foreground and distinct interrupt priorities always conflict.
The packer visits large objects first, fitting noninterfering subranges
inside existing reservations. A [bounded search](../../internal/mcs51/pack.go)
tries other orders and permits a view to span several adjacent slots.
It exhausts the orders for up to eight objects per eligibility class,
pruning with lower bounds on simultaneous storage. This optimizes the
contiguous span within a class. For larger groups, if the visit budget
cannot cover even one complete order, the packer keeps the current
reservations and skips building the pairwise conflict table.
Region selection and larger groups still use heuristics.
If the combined reservation prevents placement, the
allocator retries the original reservations and can relax the separation
between objects eligible for faster and slower spaces. The region solver
prices each reservation using the combined access weights.

If the ordinary build fails at placement, [the feasibility search](../../internal/place/fit.go)
reconsiders the logical objects before grouping. It enumerates bit
backing intervals and memoizes the remaining capacities after placing
dedicated objects. Within a free range, sliding each shared object left
until it hits a conflict or the range boundary preserves feasibility.
Trying these orders in each region covers the possible layouts without
enumerating byte addresses. The first fit wins. The search has a per-attempt
work budget and a bounded failed-state table. If the budget runs out
and no candidate fits, the diagnostic reports unknown feasibility. The enclosing searches for call graphs, spills and
frame sizes remain heuristic. The same final overlap and containment
checks apply to both placement paths.

When globals spill, the compiler tests moving individual unpinned DATA
arrays to IDATA on the winning call graph. Freeing direct addresses can
save more bytes in other functions than the array accesses cost. The
compiler also tries bit storage for ordinary unsigned byte globals whose
stores are proven to write only zero or one. This excludes volatile,
address-taken, explicitly placed and aggregate storage. Only a smaller
linked image or one that fits flash in place of an overflowing image
wins. The map distinguishes actual placements from source constraints.

For the winning size candidate, the compiler tries [reordering independent
instructions](../../internal/mcs51/schedule.go) to expose longer sequences
that can share one helper or function ending. For example, a register
copy can move past an addition if neither instruction changes an input
or output of the other. The scheduler checks register aliases, private
frame bytes, the accumulator and arithmetic flags. It stops at branch
targets, calls, inline assembly, peripheral accesses, indirect memory
operations and instructions whose effects it cannot prove safe.

The scheduler scores repeated sequences of up to six instructions and
can move an instruction up to eight places. The compiler repeats helper
selection and linking. Since different helpers can move entire groups of
functions between pages, this final trial explores estimated page shifts
of up to 64 bytes in either direction. The original image wins ties.
Builds with a speed report skip the scheduling trial.

[Scalar forwarding](../../internal/ir/forward_scalar.go) can retain a
temporary across a call when every read of a private local has a matching
store in the same block. The allocator must preserve that temporary
through argument setup and the call. Volatile, atomic, address-taken and
aggregate storage are excluded.

Each candidate uses the callee's actual argument locations to determine
which bytes must survive until a call. By default, byte arguments in
the first three positions use R5, R4 and R3 respectively. Other arguments
use callee frame slots.

[Byte arguments](../../internal/ir/byte_arguments.go) are also a candidate
for wider integer parameters copied once into a private scalar. Every read
must immediately convert to a byte. Callers evaluate the complete expression
and truncate the result before passing it. A discarded call result needs
neither a temporary slot nor a copy from the return registers.

| Result width | Default registers |
| --- | --- |
| 8 bits | R6 |
| 16 bits | R6–R7 |
| 24 bits | R5–R7 |
| 32 bits | R4–R7 |
| 64 bits | R0–R7 |

The optimizer can also use the accumulator for byte arguments and results.

The allocator follows private frame bytes through branches and loop
back edges. The promotion graph represents fallthrough by adjacency and
chains incoming branches through their source instructions. For each
argument byte in a frame slot, the callee entry joins all call sites
instead of following the preceding function. A byte can move to R2 through R7 when
the same register is free along every path from argument setup to its
last use. R0 and R1 remain available for scratch operations.
Borrowed storage stays in memory.

Forward branches also carry known register and accumulator
values to their targets. Only facts shared by all incoming paths survive
a join. Loop headers and call targets start with unknown values.
After promotion the compiler folds copies through temporary registers,
then repeats value and liveness analysis once to remove redundant moves.

The second pass allocates registers for private caller bytes that
survive calls. It visits callees first and records the registers used
by each function and all its nested calls, including argument and
result registers. A caller can use a register only if every call in
the byte's live range leaves it untouched.

The size search can also pass one argument byte and return one result
byte in A, chosen independently for each function.
A wider value can use A for one byte while the others stay in their
usual locations. The compiler counts copies at every call and return.
It can move a frame store into the callee only if all callers end
argument setup with that store. Borrowed parameters keep their existing
storage. Each inlining choice retains the smaller linked image after
comparing register allocation with and without accumulator transfers.

Shared sequences can include calls. Before accepting a candidate the
compiler walks the machine control flow, including both branch successors,
tail jumps, register saves and interrupt entry. It rejects candidates whose combined foreground and
interrupt depth exceeds the reserved stack.

## Integer promotions and byte arithmetic

The backend tracks how many low bytes each use needs, propagates upper
bounds across calls and stores, and tracks ranges for byte and word
expressions. A comparison can use one byte when both operands fit the same signed or
unsigned byte range. Comparing a signed byte with an unsigned byte may
still need a word because `-1` and `255` have identical low bytes.

For [multi-byte equality](../../internal/mcs51/compare.go) the backend
can branch on the first differing byte after capturing volatile operands.
It combines zero bytes of a literal with `ORL`. For an all-ones sentinel
such as `0xffffU`, it combines every byte with `ANL` and complements the
result. The accumulator is then zero exactly when all bits were set.

Ordered comparisons can branch directly on the carry flag. When C code
stores the result, `CLR A` and `RLC A` copy carry into the low bit of
a zero byte. For the opposite condition, `CPL C` first inverts carry.
Both forms avoid a branch around a second assignment.

For a private scalar `int x`, a guard such as `x >= 0 && x <= 255` can
enable `DIV AB` on the guarded path when the divisor also fits an unsigned
byte. Branch facts follow single-predecessor forward paths. Calls, stores,
joins and loop headers discard them. A volatile read cannot constrain a
later read of the same object.

For two directly available unsigned bytes, `(a + b) >> 1` needs the carry
out of the low byte. The selector keeps the nine-bit sum in the carry flag
and accumulator. A single `RRC A` then gives the average. Other constant
shifts and divisions by powers of two can rotate in either direction and
mask the result. A test such as `a + b > 255` can branch on carry directly.

For widened subtraction the backend stops at the last byte that can
be nonzero in either operand. The borrow supplies every higher result
bit. A sign test can branch directly on carry. When a wider result is
needed, `SUBB A,ACC` turns the borrow into a fill byte and preserves
carry for a following arithmetic right shift. Far pointer subtraction
uses this rule because pointers into the same array share their
address-space tag. The signed byte distance is computed before division
by the element size.

In staged searches the compiler keeps ordinary subtraction, division,
multiplication and branch-based comparison results during inlining.
A local saving can disrupt instruction
sharing and change which helpers stay out of line. The final scheduling
pass tries the shorter arithmetic forms together on the
winning call graph and keeps the smaller linked image. For small images
the normal backend selects the compact forms directly. A counted shift
loop may take more cycles than a multiply even when it saves flash.

For unsigned 16-, 24-, 32- and 64-bit products by literal powers of
two, whole-byte shifts move the surviving bytes toward higher addresses.
The backend copies overlapping bytes from high to low and zero-extends
narrow inputs before shifting the remaining bits. The shift needs no
wide multiplication scratch space. A truncated result can discard the
entire product while preserving volatile operand reads.

Constant logical shifts can also discard whole input bytes before
shifting the remaining bits. For example, a 16-bit right shift by nine
needs just the high byte shifted once and a zero high result byte.
In-place moves run from low to high for right shifts and high to low
for left shifts. The compiler keeps an existing in-place loop when
multiple bytes and multiple shift steps remain. Arithmetic right shifts
retain sign extension, and explicitly unrolled shifts keep their speed
selection.

[Byte comparisons and scaled sums](../../internal/mcs51/counter.go)
can use carry and individual lanes. In `x + 1 < limit` with unsigned
bytes, carry rejects the promoted value 256. This shortcut requires a
side-effect-free limit read. For a 16-bit sum with a conditional multiple
of 256, only the high byte needs an addition. A following right shift
narrowed to a byte can merge the required bits directly.

## Backend instructions

Emit typed instruction forms with `Asm.emit` and `Asm.jump`. The
[opcode table](../../internal/mcs51/opcode.go) describes each form's
shortest width, carry effect, direct operand count, encoding and available
register or immediate variants. Branch relaxation and inline assembly
determine variable widths. When adding a form, also check the register,
frame and scheduling analyses for operand-specific effects.

Opcode numbers are local to the compiler. Listings and persistent search
keys use the mnemonic. The textual assembler interface accepts mixed case.

## Searching for short instruction sequences

Run [seqsearch](../../internal/seqsearch/main.go) from the repository root.
With no operands it tries all 256 masks in `SUBB A,ACC` followed by
`ANL A,#mask`. Each command-line operand is a separate sequence of hex
bytes. For example, `c333` encodes `CLR C` followed by `RLC A`.

```sh
go run ./internal/seqsearch
go run ./internal/seqsearch -live ac -copy c333
go run ./internal/seqsearch -bytes 4 -live a 95e05410 95e05408
```

The search builds instruction tables with the simulator and enumerates
replacements in order of encoded size. It merges prefixes only when A
and carry agree on all 512 initial states. At the end, `-live a` checks
A alone, `-live c` checks carry alone and `-live ac` checks both. Here
`ac` means A and carry together. Auxiliary carry and overflow are always
ignored. With `-copy`, R0 is read-only and contains the entry value of A
even after A changes.

With `-pair`, A and R0 vary independently. The search includes register
writes and exchanges. The final R0 must match the original sequence
unless `-scratch` is set. For example, these commands search for ways to
add carry to a byte and to compare a byte using carry alone.

```sh
go run ./internal/seqsearch -pair -live ac e83400
go run ./internal/seqsearch -pair -live c e834ff
go run ./internal/seqsearch -listing firmware.hex.lst -live ac -bytes 4
```

The listing option selects pair mode and extracts distinct windows of
two through six instructions involving a single Rn, renamed to R0.
It skips data, inline assembly and gaps. These are candidate patterns
only. Check control-flow entries and liveness in the backend before
rewriting a site.

Pair mode uses 32 fixed boundary and pseudorandom inputs to group
prefixes. This can miss a shorter encoding. Every reported match is
checked over all 131,072 combinations of A, carry and R0. For example,
`CLR A` followed by `SUBB A,R0` borrows when R0 is nonzero or carry was
set. Loading R0 into A and adding 255 with carry sets carry under exactly
the same condition. The accumulator results differ, so the
[backend](../../internal/mcs51/carry.go) needs A dead for this rewrite.

Only strictly smaller sequences are printed. The vocabulary covers a
subset of straight-line operations and selected immediate constants.
The default bound is three bytes. Larger bounds through five bytes can
require substantially more memory. A missing result says nothing about
instructions or constants outside that search.

The compiler uses individual verified rules in the
[peephole pass](../../internal/mcs51/peephole.go). For example, after a
copy between A and Rn, adding Rn doubles A and puts the high bit in carry.
When a temporary register holds a copy of another register solely for
an `ADD` after a literal load into A, the [forwarding pass](../../internal/mcs51/forward.go)
lets the addition read the original register directly. An incoming
branch or another use of the copy prevents this rewrite.

Adding zero to A preserves its value and clears carry. The peephole pass
keeps `CLR C` if any successor needs that carry and removes the addition
entirely otherwise. Explicit PSW accesses disable these arithmetic rewrites.

For a carry-dependent mask of 0x10, clearing A and rotating through carry
puts the bit at position zero. Swapping nibbles moves it to position four.
This form clears carry, so the pass checks that carry is dead. Keep
assembly listing explanations with any non-obvious sequences. Check
both the text and HTML listings, test against an independent expected
result and measure the complete linked image.

## Register and helper allocation

Every temporary must be defined and used within one basic block.
[Lifetime repair](../../internal/ir/spill.go) regenerates constants and
immutable argument reads in each block that needs them. For other values,
it saves the original result to a compiler-generated local and reloads it
once per consuming block. For example, a saved hardware register value
survives an inlined conditional without a second hardware read. Values of
the same type with disjoint lifetimes can share a slot. Straight-line
inlining needs no such saves.

The allocator uses R2–R7 for block-local temporaries. It reserves live
incoming parameter registers. Values that cannot safely stay in a
register across a call use frame storage.
A comparison can consume a call result in its return registers. Shifts,
conversions and bytewise arithmetic can reuse an input's register range
at its final read if all additional bytes are free.

Unchanged functions share the names and widths of loads, volatile
locals, address-taken locals and aggregate storage. Each placement
resolves these names to current frame addresses. A load below the
callee's frame can keep borrowed caller storage live. A volatile or
indirect use in any overlapping frame prevents register promotion
of that byte. Threaded builds use the same promotion pass. The scheduler
reserves its time slice counter and busy flag directly in DATA. Both use
the volatile exclusion mask because an interrupt can observe them between
foreground instructions.

[Register and frame liveness](../../internal/mcs51/forward.go) start
with a backward sweep. Each branch passes through all bits live at
its target, so a missing bit at the branch identifies work to repeat.
Propagation follows fallthrough predecessors until their live sets stop
changing. The solver rechecks edges until all are satisfied. The rule
requires monotone transfers and branches that preserve target bits.
Each changed assembly stream gets a fresh solve, including the current
call inputs, result masks and inline assembly constraints. Promotion
scratch belongs to one reduction at a time and carries no decisions
between candidates. For promotion across calls, the allocator first
collects the frame bytes live immediately after any call. Only those
bytes need a search for reaching definitions in this pass.

On the winning size candidate, the [register allocator](../../internal/mcs51/promote.go)
also tries promoting frame bytes in descending order of estimated flash
savings. It prices each live range independently using register encodings
and removable copies, then rechecks availability after each allocation.
The original allocation wins ties after scheduling, outlining and placement.

The map identifies arithmetic helpers by `@arith.` labels, outlined code
by `@outline.` and shared endings by `@tail.`. Function sizes count calls
and jumps at their sites and count each shared ending at its destination.

The backend searches for repeated runs of 4 to 48 bytes. A count of
four-byte prefix matches bounds how many sites can share a helper.
The matcher skips lengths that cannot cover the cost of the calls,
helper body and return even if every site is usable. For streams up to 64 KiB
the compiler also indexes eight-byte prefixes at instruction boundaries.
It bounds a run by the longest common prefix at disjoint byte offsets.
Buckets with eight or more starts retain the full search length. The
remaining runs are grouped by hash, with exact comparisons of encoded bytes,
instruction count and final call target. Collisions only cost extra
comparisons. Candidates stay in discovery order before sorting by
savings, length and first site. Branches and
their targets must move together. A final call can become a jump that
reuses the return address. Untargeted source labels inside a shared run
map to its call site. The compiler compares linked images using two- and
three-byte estimates for the cost of new calls.

Source-declared interrupt handlers save registers on entry and jump to a
shared restore sequence ending in RETI. For [hot functions](../speed.md), the compiler can
keep arithmetic loops and repeated sequences inside the function to save
call and return cycles. Verify interrupt timing on hardware.

## Recursion and frame placement

Reserving the stack in upper IDATA can require another placement pass.
Within one candidate, the compiler reuses instruction selection and the
allocated frames when the selector's view of all locations and the end
of direct storage match. It still checks the new stack and XDATA limits.

Before recursion lowering, [tail call analysis](../../internal/ir/tail.go)
follows a call result through forward jumps, private scalar copies and
integer conversions that preserve every result bit. It puts the return
next to the call while keeping shared return paths intact. Outside
recursive components the [backend](../../internal/mcs51/tails.go) can
replace a machine call followed by a return with a jump.
In a hot local-code trial, repeated guarded tail calls to the same
function can branch to one nearby jump. The continuing path falls
through. The returning path contributes no values to the join, so the
compiler can retain registers from the guard across that exit.

[Direct scalar recursion](../../internal/ir/recursion.go) can use a
loop with separate save arrays. [Component lowering](../../internal/ir/cycles.go)
handles the general case. The first reachability walk detects back edges
after callback resolution. On cyclic paths, request full addresses for
specialized pointer arguments, then split interrupt contexts and find
the strongly connected components of the resulting graph.

Each external entry into a component gets a merged body with its
original parameter and result convention. A branch boundary after a
suspending call forces temporary lifetime repair before the liveness
walk. All arguments are evaluated before any parameter is replaced.
A tail call from a member without resident objects jumps directly to
the next body. It reuses the current resident area even when another
member needs space there. Suspended ancestors keep their own areas.
Return paths store results by type. A continuation restores the live
scalars before consuming its result. Internal jumps leave an acyclic
machine call graph for the hardware stack analysis.

In a packed frame the top offset points just beyond the current
activation's resident area. The area is as large as the largest member's
aggregate, volatile and addressable storage combined. On suspension,
check capacity, save the live scalars, append the site byte if needed,
and advance past the child's resident area. A return reads the site
immediately below that area. The site determines how far to rewind.
A pointer into an ancestor's resident area remains valid throughout.

Bounded placement sizes a local array for the largest suspension times
the number of suspended callers plus one resident area. XDATA mode
shares a fixed global allocation and top offset across nested components
within an execution context. Each component saves its incoming top in
its own ordinary frame. A byte check compares the current top against
the budget minus the required space before adding, so an overflowing
addition cannot bypass the guard.
