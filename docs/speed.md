# Optimizing for speed

Start with the size-optimized build and measure a representative workload.
Mark a function, loop or block with `[[djnz51::hot]]` to let djnz51 spend
flash on it. The hint allows a faster implementation if one fits. It
doesn't guarantee a speedup.

## Speed selection

Save this as `scale.c`. The volatile input and output make all 100
iterations observable, even with no sensor attached.

```c
#include <stdint.h>

volatile uint16_t sample;
volatile uint8_t result;

[[djnz51::hot]]
static uint8_t scale(uint16_t x) {
    return (uint8_t)(x >> 3);
}

void main(void) {
    for (uint8_t i = 0; i < 100; ++i) {
        result = scale(sample);
    }
}
```

Compare a build with hints disabled to a build with the hint enabled.

```sh
djnz51 -target efm8sb10f8g -speed=0 -o base.hex scale.c
djnz51 -target efm8sb10f8g -o fast.hex scale.c
```

Keep both matching `.hex.map` files. The simulator stops before
`SJMP @halt` on return from `main`, measuring startup and exactly
100 samples in each build.

```sh
djnz51 sim -target efm8sb10f8g base.hex
djnz51 sim -target efm8sb10f8g fast.hex
```

In one build, expanding the shift cost 7 bytes (42 to 49) and reduced
the simulated total from 4,968 to 3,668 SYSCLKs. Check `Speed.Changes` in
`fast.hex.map` to see which choices your build made. Comparing both images
at a fixed step limit would include different amounts of idle time.

### Marking a loop or block

Place the attribute immediately before a `while`, `do`, `for` or compound
statement. The loop hint covers its control expressions and body, including
the condition of an empty polling loop.

```c
[[djnz51::hot(2, 16)]]
while ((uint16_t)(counter - start) < 600U)
    ;

[[djnz51::hot(1, 8)]] {
    uint8_t scaled = sample >> 3;
    total += scaled;
}
```

The optional second argument sets a flash budget in bytes for that
statement. It must be an integer constant from 0 through 65536.
A zero budget permits a faster image of equal or smaller size. Without
arguments, `[[djnz51::hot]]` selects level 2 with no explicit budget.
The innermost marked statement owns each operation. A hint on a call
can make that site eligible for inlining. Other calls to the same
function retain their own priorities.

The compiler compares complete linked images. It charges the net change
in occupied bytes to the statement that triggered each accepted change,
including any changes to branch widths or shared routines elsewhere.
Savings give that statement more room for later changes. A statement
must improve its own estimated timing and the combined score to spend
its budget. The budget limits flash growth, not stack use or execution
time. Check the stack estimate in the map.

On large programs with many single-use helpers, the compiler screens
statement changes using the baseline inlining and stack choices. This
can miss a speedup that depends on a different layout. Each shortlisted
change goes through the full size search before the compiler checks
its timing and flash budget.

### Choosing a level

| Attribute | Additional choices the compiler tries |
| --- | --- |
| `[[djnz51::hot(1)]]` | Expand constant shifts, including the short rotate sequence for a 16-bit right shift narrowed to a byte. |
| `[[djnz51::hot(2)]]` or `[[djnz51::hot]]` | Also inline straight-line leaf calls, keep shared arithmetic and repeated code local, prioritize the marked accesses for direct RAM and registers, and unroll context transfers for a [hot scheduler tick handler](threads.md#supplying-the-tick). |
| `[[djnz51::hot(3)]]` | Also unroll eligible counted loops with a private integer counter and a proven count of 2 through 256 iterations on the path that completes the loop. |

The highest level on any declaration of a function wins across translation
units. File-local functions keep distinct identities. The command-line
option `-speed=N` caps these levels at N (default 3). Use `-speed=0` to
ignore all hints while retaining whole-program size optimization.

Even with speed hints disabled, the compiler tries a byte countdown for
[eligible loops](development/optimizer.md#counting-loops) whose counter
serves only to control iteration. For example, `for (int i = 0; i < 100; ++i)`
can use a single register and a two-byte `DJNZ` back edge.

The inliner can duplicate a leaf at multiple call sites. It skips marked
callees, local frames, internal branches and inline assembly. Loop unrolling
requires level 3 and accepts forward branches, `continue` and early
`return` statements. A return in any copy immediately leaves the function.
A `break`, a jump out of the loop, an internal cycle, inline assembly or
another entry into the loop prevents expansion.
The counter must be private and unchanged by the body. Expansion is
limited to 8,192 copied IR instructions per loop.

For a budgeted loop such as `[[djnz51::hot(3,32)]] for (...)`, the
compiler can also try two iterations per pass. This requires an even
count of at least four and a test before the body that leaves the counter
unchanged. Pairing also applies when full expansion exceeds the IR limit.
A hint permits a transformation without requiring it.
Explicit RAM region constraints always apply.

### How the compiler spends flash

The compiler links the size baseline first. It ranks faster alternatives
by estimated weighted cycles saved per added byte, preferring improvements
that cost no extra space. It links the combined choices again as it goes.
An alternative must improve the score and fit the target address range,
including interrupt vector gaps and any trial origin. A large change that
does not fit leaves room for smaller ones. After accepting a change,
the compiler can reconsider earlier choices because shared code and
page placement can change their cost. It makes at most one extra pass
over those choices, applying the same budgets. This search can miss
combinations, and compiling many marked sites can take longer.

For statement hints, the compiler starts from the build with any
function hints applied. The map identifies each statement in
`Speed.Changes[].Region` by function and ordinal. `Speed.Budgets`
records explicit limits and `Speed.Spent` records net changes when
limits are present. A negative value indicates a saving. When both
kinds of hint are present, `Speed.Functions` holds the function report.

The JSON map's `Speed` section compares occupied bytes and records the
selected `Changes`. A change's `PC` indexes the original function IR
(`-1` for a function-wide change). `Sites` gives cycle estimates and
linked addresses for matched narrow right shifts. Check `ByteDelta` for
the change in flash use. A different chip, calling convention or set of
linked functions can change which optimizations fit.

`DefaultScore` and `Score` rank alternatives. They use the selected core’s instruction
timings, count both arms of a branch, charge callees at each call and
count joins once. All speed levels use proven counts up to 4,096
iterations, including nested loops that stay rolled. For level 3 loops
with early returns, the score uses the count for a complete run. Other
early exits and unresolved counts use one traversal. Constant
shifts also contribute repeated work. Levels weight functions
in the ratio 1:2:3. For a function inlined in the baseline, the score
uses its surviving caller. Calls between marked functions can contribute
to both scores. Measure the complete workload before relying on a deadline.

### Weighting with a simulator profile

For a representative workload, build a baseline, record a profile, and
supply it when compiling the same sources. Use `scale.c` above and keep the
baseline map next to the HEX file.

```sh
djnz51 -target efm8sb10f8g -speed=0 -o base.hex scale.c
djnz51 sim -target efm8sb10f8g -json base.hex > run.json
djnz51 -target efm8sb10f8g -profile run.json -o weighted.hex scale.c
```

A profile changes the relative importance of marked code. With only one
hot function called on every iteration, `weighted.hex` can be identical
to `fast.hex`. For a program with several hot paths, exercise all the
important ones while collecting the profile.

The compiler checks the profile's target and image fingerprint against the size
baseline. Regenerate the profile after any change to the baseline HEX.
It multiplies each marked function's or statement's priority by its highest
instruction hit count (capped at 65,536). Unvisited code gets zero weight.
This measures activity within functions and does not predict individual
branch outcomes. Check that the simulator reaches the intended paths.
A firmware image waiting for hardware input may spend the entire run
polling. Use the [profiler](simulator.md#command-line-profiling) and
hardware measurements to check results.
