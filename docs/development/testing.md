# Testing the compiler

Run commands from the repository root with the [pinned tools](README.md).
Start with `go test ./...` and `go vet ./...`. The default suite uses
the checked-in simulator and requires no hardware or vendor toolchain.
Run a focused test with `-count=1 -v` to bypass the Go test cache and see
any skipped cases. See [CI settings](release.md#continuous-integration)
for the additional tools and sample sizes used on pushes.

* [Build the MAX7219 display firmware](../../benchmarks/max7219/) for the EFM8BB31F64G as part of the default suite.
* [Check C11 diagnostics](#c11-compatibility) or [generate more cases](#generated-c11-checks).
* [Fuzz pointer expressions against sanitized Clang](#pointer-expression-fuzzing).
* [Compare pointer-heavy algorithms with Clang](#algorithm-and-qualifier-checks).
* [Run the compiler robustness matrix](#continuous-compiler-robustness-tests) and replay failures.
* [Run randomized programs](#randomized-correctness-checks) and [replay a failure](#replay-a-failure).
* [Compare the simulator with s51](#simulator-verification) or [check interrupt handling](#interrupt-checks).
* [Rebuild the offline simulator](#rebuilding-the-offline-simulator) after CPU, peripheral or browser bridge edits.
* [Measure library costs](#arithmetic-and-library-costs), [profile a rebuild](#compiler-resource-measurements) or [compare code size with Keil](#compare-with-keil).
* [Run a structured campaign](#structured-differential-campaigns) with the Go worker and Python driver.
* For hardware, read the [Pico bench prerequisites](#optional-dedicated-pico-bench) or [Pi setup](pi-spi.md) before running tests.

## C11 compatibility

The [C11 audit](c11.md) maps the language clauses and required headers to
regression tests and describes the scope of the comparisons.

The first command uses only Go. The optional
Clang check compares the classification of every input with Clang
in C11 mode using its own headers. The MSP430 target and unsigned
plain char match the tested widths, including 16-bit object pointers.
The test disables the strict-prototype warning because C11 permits
non-prototype declarations. Clang does no 8051 code generation here.

```sh
go test -count=1 -v ./cmd/djnz51 -run '^TestC11Compatibility$'
DJNZ51_TEST_CLANG=1 go test -count=1 ./cmd/djnz51 -run '^TestC11Compatibility$'
```

[TestFreestandingTranslationLimits](../../internal/mcs51/translation_limits_test.go)
generates one program exercising the freestanding minima in C11 §5.2.4.1
together, then compiles and runs it in the simulator. Both LB1 targets
use a volatile selector for the 1023-case switch. The 8 KiB SB1 uses
a constant selector so the comparison chain fits in flash. The 65535-byte
object minimum applies only to hosted implementations.

## Generated C11 checks

The [generated tests](../../cmd/djnz51/generated_c11_test.go) pair a valid
program with a constraint violation for each seed. They combine pointer
conditionals, updates, qualifiers, static addresses, aggregate copies,
array and union members, nested row pointers and callback calls.
The default run uses 96
seeds. CI also checks the expected classification with Clang.

Run a larger sample or reproduce a single case by seed with

```sh
DJNZ51_TEST_CLANG=1 DJNZ51_C11_CASES=600 go test -count=1 ./cmd/djnz51 -run '^TestGeneratedC11$'
DJNZ51_TEST_CLANG=1 go test -count=1 ./cmd/djnz51 -run '^TestGeneratedC11$/^seed_16$'
```

The case count must exceed the selected seed. These checks compare
acceptance and diagnostics. The [simulator tests](../../internal/mcs51/composition_test.go)
check runtime behavior separately, including pointer initializers across
DATA, IDATA, XDATA and CODE. The [declarator tests](../../internal/mcs51/declarator_test.go)
exercise nested types through actual loads, stores and calls.

With `DJNZ51_TEST_CLANG=1`, the [runtime comparison](../../internal/mcs51/clang_composition_test.go)
compiles 32 generated functions with native Clang and djnz51. It compares
all 256 byte inputs for each function against the 8051 simulator. The
programs combine row indexing, callback replacement, pointer chains and
aggregate expressions. They avoid dependence on host pointer sizes and
integer widths. Run this check with

```sh
DJNZ51_TEST_CLANG=1 go test -count=1 ./internal/mcs51 -run '^TestClangComposition$'
```

## Pointer expression fuzzing

[TestPointerExpressionCorpus](../../internal/mcs51/pointer_expression_test.go)
runs a fixed selection of expressions chosen for compiler coverage and
variety. For every byte input, it compares the simulated index, value
read and contents of both records with a Go calculation. It runs without
Clang or a local fuzz cache.

```sh
go test ./internal/mcs51 -run '^TestPointerExpressionCorpus$' -count=1
```

[FuzzPointerExpression](../../internal/mcs51/expression_fuzz_test.go)
builds C lvalues from nested subscripts, pointer arithmetic, member
access and generic selections. A post-increment makes repeated evaluation
observable. The default test compiles the seed corpus. To compare the
simulated result for every byte input with native Clang, run

```sh
DJNZ51_TEST_CLANG=1 go test ./internal/mcs51 -run '^FuzzPointerExpression$' -count=1
DJNZ51_TEST_CLANG=1 go test ./internal/mcs51 -run '^$' -fuzz '^FuzzPointerExpression$' -fuzztime=5m -parallel=4 -fuzzminimizetime=1x
```

The generator bounds indices and intermediate values for both targets.
Clang needs the AddressSanitizer and UndefinedBehaviorSanitizer runtimes.
The test discards cases with sanitizer diagnostics before compiling for
the 8051. A clean run cannot rule out all undefined behavior. Omit
`DJNZ51_TEST_CLANG` for faster compile-only fuzzing. To replay a saved
failure, use the `-run` pattern printed by Go with the same environment.

## Algorithm and qualifier checks

The [algorithm tests](../../internal/mcs51/algorithm_test.go) run a queue
with a pointer to its last link against an independent Go calculation.
The [volatile tests](../../internal/mcs51/qualified_memory_test.go) change
a pointer or data byte between two simulated reads. Both run by default
on LB12F32E and LB12F64E to cover two- and three-byte addresses.

The [qualifier tests](../../internal/ir/qualifier_layers_test.go) check
accepted and rejected expressions and the types selected by `_Generic`.
Use Clang as a second check with

```sh
DJNZ51_TEST_CLANG=1 go test -count=1 ./internal/ir -run 'NestedQualifiers|ConditionalPointerQualifiers|QualifiedRowFields'
```

For a larger runtime comparison, download the six public sources in
the [manifest](../../internal/mcs51/testdata/algorithms.txt) once.
The test checks each SHA-256 digest before extracting and compiling C.
It runs offline when the directory is populated.

```sh
export DJNZ51_ALGORITHMS="$(mktemp -d)"
while read -r name digest url; do
  curl -fsSL "$url" -o "$DJNZ51_ALGORITHMS/$name" || break
done < internal/mcs51/testdata/algorithms.txt
go test -count=1 -v ./internal/mcs51 -run '^TestClangAlgorithms$'
```

The corpus exercises Simon Tatham’s list merge sort, OpenBSD tail queues
and splay trees, utlist circular lists, klib sorting and selection, and the
overlapping copy loop from zlib’s puff decoder. Each driver uses all 256
byte seeds. Native Clang and each linked simulator image run the same C
kernel. Compare node indices, link relationships and output bytes to
avoid depending on address encodings or structure padding. Integer inputs
and signed intermediates fit 16 bits. The sort drivers emit the low two
bytes of each integer in a fixed order.

To isolate a case, append the driver and target to the test pattern,
for example `-run '^TestClangAlgorithms$/^queue$/^efm8lb12f64e$'`.
A mismatch reports the seed and both byte sequences. When updating
a source, review the selected line ranges and the host assumptions
before changing its digest.

## Randomized correctness checks

For compiler development, the [frontend guide](frontend.md) follows
a pointer update from C syntax through type checking to IR and explains
how to test each stage.

The default suite checks eight seeds per family against an independent
Go calculation. For a larger run, choose a family and a range of seeds.
Add `-sdcc` with SDCC on PATH or `-keil` with the [setup below](#compare-with-keil).
To try a single case with Go alone, run
`go run ./cmd/djnz51 bench random -family alias -seed 17 -count 1`.

```sh
go run ./cmd/djnz51 bench random -family expression -count 2000
go run ./cmd/djnz51 bench random -family mutation -seed 4 -count 1 -sdcc
go run ./cmd/djnz51 bench random -family wide -seed 42 -count 1 -sdcc -keil
```

Each seed builds two C files together in eight configurations. Two use
the production search at normal and trial origins. Three isolate backend
choices (baseline, register allocation and nested helpers). Two force
persistent state into IDATA or XDATA. The last uses the seed to place
history and result independently in DATA, IDATA or XDATA. Each image
processes 32 inputs from reset. The runner checks both result bytes.
Reference builds use SDCC's small model with `--std-c11` or Keil SPEED.

| Family | What it tests |
| --- | --- |
| `arithmetic` (default) | 16-bit shifts, unsigned wraparound and signed division in a loop |
| `alias` | Two pointers into one array across nested calls |
| `expression` | Nested branches, casts, unsigned arithmetic and pure calls |
| `mutation` | Direct and indirect updates to local bytes |
| `signed` | Signed 16- and 32-bit division and remainder with both divisor signs |
| `pressure` | Values live across sibling calls to a shared helper. See also [interrupt tests](#interrupt-checks). |
| `variadic` | A promoted byte, a 64-bit value and a word passed through `...` (use SDCC) |
| `wide` | Two 32-bit values across switch arms and loop exits |
| `promotion` | A signed byte added to an unsigned word |

### Known discrepancies

* With `-family expression -seed 8`, the first result
  simplifies to `~y + y` in 16-bit unsigned arithmetic. Go and djnz51
  produce `0xffff`. SDCC 4.6.0 produced `0xc0ff`.
* With `-family mutation -seed 1605 -count 1 -sdcc`, SDCC 4.6.0 uses
  the value of `*p` (6) as one operand of `a * a` on input 3. Both
  operands should be 228. SDCC returns low byte 188. Go and djnz51 give 244.
* With `-family promotion -seed 1`, SDCC 4.6.0
  zero-extended the signed byte, producing a high byte of `0xca`
  for the first input. Go and djnz51 agree on `0xc9`.

### Compare randomized image sizes

With a [licensed C51 installation](#compare-with-keil), run

```sh
go run ./cmd/djnz51 bench random -keil-size -family signed -seed 1 -count 2
```

Each seed checks both C51 SPEED and SIZE in the simulator. The reported
delta is the normal djnz51 image size minus the smaller C51 image size,
including the test driver. Even a one-byte excess keeps the sources and
build outputs under `.bench/random-*`. The run continues through the
remaining seeds and exits unsuccessfully if any image was larger.
Correctness failures stop the run immediately. The default Go tests
check selected size limits without invoking C51.

### Replay a failure

The runner stops at the first correctness failure and keeps its sources and build
outputs under `.bench/random-*`. Replay with `-seed N -count 1` and the
same family and reference flags. A mismatch identifies the compiler and transaction.
For a djnz51 byte mismatch the runner also saves a smaller reproducer when
possible under `reduced-<variant>/`, including C sources, HEX, listing, map
and `trace.json`. It shrinks input history while preserving the failing sample,
command and exact expected and observed bytes. Arithmetic, alias, expression,
pressure and mutation cases also support source simplification. Compiler
errors, simulator failures and external compiler mismatches skip reduction.
These checks cannot validate hardware timing or peripheral behavior.

## Continuous compiler robustness tests

The offline suite runs small fixed cases with the ordinary Go tests. Use
the pinned tools from the repository root. The following commands run
the default, pull request and scheduled samples respectively.

```sh
mise exec -- go test -count=1 ./...
DJNZ51_MATRIX=push mise exec -- go test -timeout 6m -count=1 -v -run '^TestRobust' ./internal/bench ./internal/mcs51 ./cmd/djnz51
DJNZ51_MATRIX=full DJNZ51_SEED=20261229 mise exec -- go test -timeout 6m -count=1 -v -run '^TestRobust' ./internal/bench ./internal/mcs51 ./cmd/djnz51
```

[The matrix](../../internal/bench/robust_test.go) compiles pressure, alias
and mutation kernels as two units. Each linked image starts from reset and
runs 32 transactions, comparing both result bytes per input to the Go
model. The driver varies array indexing, the availability of two constants
at compile time, placement and initial RAM. Full runs check all 96 pairwise
combinations of these four dimensions per family. Some rows also reverse
unit order and prefer high free registers and frame slots. Each alternative
candidate owns its selection and frame caches. The simulator checks stack
balance at mailbox boundaries and guards unused memory.

| Sample | Seeds per family | Rows per seed | Images run | Inputs |
| --- | ---: | ---: | ---: | ---: |
| Default | 1 | 2 | 6 | 192 |
| Push and PR | 1 | 8 | 24 | 768 |
| Scheduled and manual | 5 | 16 | 240 | 7,680 |

Seed 17 is fixed. Full runs add four successive unsigned seeds starting
at `DJNZ51_SEED`, skipping 17. CI logs the start seed. Supply that value
in a manual dispatch to repeat a nightly run.

### Reproduce and reduce a mismatch

Download the `compiler-robustness` artifact after a failed job. In a local
run, set `DJNZ51_ARTIFACTS` to a fresh **absolute** directory before running
the matrix to retain the same files. The path is relative to the package
working directory if supplied as a relative path. For example, run

```sh
export DJNZ51_ARTIFACTS="$PWD/.bench/robust-$(date +%s)"
DJNZ51_MATRIX=push mise exec -- go test -count=1 -run '^TestRobustMatrix$' ./internal/bench
case_dir="$DJNZ51_ARTIFACTS/pressure-17-07"
DJNZ51_REPLAY="$case_dir/case.json" mise exec -- go test -count=1 -v -run '^TestRobustReplay$' ./internal/bench
```

Each case records both C units, its settings and the entire input and
expected output history before compilation. A bad response saves the
linked image, map, listing, actual bytes and first mismatch. The matrix
automatically tries to remove each perturbation and invokes the bounded
history and source reducer. It keeps only reproductions of the same bad
byte on the same command and sample. Replay `reduced.json` in place of
`case.json` to check the result. The original case survives a failed
reduction. Replay uses the saved source and observations directly.
Compile diagnostics and simulator failures are reported separately and
do not establish a wrong answer. For fixed fixtures use their logged Go
test name with `-count=1 -run` in the owning package.

### Maintaining coverage

* Start a regression with the smallest defined failing program, a nearby
  passing control and an independent expected value. Follow the
  [historical probe guide](historical-bugs.md). Keep these tests in the
  default suite even when a scheduled seed originally found the error.
* Extend [source variants](../../internal/mcs51/robust_source_test.go) only
  when the rewrite preserves promotions, bounds, evaluation count and
  sequencing. Check each observable separately, including effects that
  distinguish an incorrect rewrite. For a new matrix dimension derive
  random choices from a stable name, record them, add a reduction step
  and check the required pairs. Version changes to case generation.
* [Evaluation tests](../../internal/mcs51/robust_eval_test.go) check
  residual calls, rollback, metadata and SB1 register traces. [Link tests](../../internal/mcs51/robust_link_test.go)
  compare cold and warm builds, header edits, undo and independent
  processes. [Diagnostic tests](../../cmd/djnz51/robust_diagnostics_test.go)
  pair invalid inputs with successful recompilation. Add small malformed
  examples to `FuzzParserRecovery` for continuous mutation.
* [Volatile trace tests](../../internal/mcs51/volatile_trace_test.go) supply
  a fresh sample on each register read. Compare the ordered reads, writes
  and expression result for both byte-only and bit-addressable registers.
  Keep additional reads sequenced so the expected trace is unambiguous.
* [Perturbation tests](../../internal/mcs51/robust_perturb_test.go) change
  one dead register at a time and check both branch outcomes before and
  after forwarding. Poison stack bytes only after SP drops and shared
  local storage between blocks at a sequenced marker. Sweep live sample
  counts across frame sizes and vary a cold branch across the relative
  jump limit in all six link orders. Run the input that enters the branch
  as a control alongside the inputs that skip it.
* In [the peephole harness](../../internal/mcs51/robust_machine_test.go),
  add the original sequence, a barrier that blocks the rewrite, and a
  hand-calculated result. Identify the common exit by label and compare
  all live effects. Check that the rule fired and that a bad replacement
  fails. Full runs enumerate 256 × 256 × 2 operand and carry states per rule.
* Run `mise exec -- python3 scripts/compiler_mutations.py` to check test
  sensitivity. Temporary Go overlays change one compiler decision at a
  time. Each named test must pass unmodified, then fail with its specific
  diagnostic. A missing test, stale anchor, compile error or timeout fails
  the check. When a rule changes, move its anchor to the equivalent
  decision and verify the expected symptom. Add a focused regression for
  any surviving semantic mistake.
* Measure several uncached runs on the same host. Keep the local sample
  within about 10% of baseline. Move costly combinations to the full
  sample and measure CI timings before raising quotas. Retain a fixed
  minimum per family and the coverage assertions. Check shared state with
  `mise exec -- go test -race -count=1 -run '^TestRobust(Reset|Repeatability|Slots|Matrix|Link)$' ./internal/bench ./internal/mcs51`.

### Optional dedicated Pico bench

`TestRobustC2D` builds one SB1 image, decodes simulated P2.7 transitions,
checks six framed results and exercises failed captures and restores
with a fake probe. It runs offline. The physical test requires the
`robustpico` build tag and explicit authorization. Use only a dedicated
EFM8SB10F8G with [Pico wiring](../hardware.md#raspberry-pi-pico-2),
exclusive C2D access, stable power and an agreed restore image. Set
`port` to the probe device and `backup` to a new, persistent, absolute
HEX path outside the checkout. Run only when authorized to temporarily
program the board and restore its current contents.

```sh
mise exec -- go test -count=1 -v -tags robustpico -run '^TestDedicatedPicoBatch$' ./cmd/djnz51 -args -bench-pico "$port" -bench-backup "$backup" -bench-program
```

This resets the MCU, backs up and verifies every affected 512-byte page,
programs one batch covering at most two pages, captures for three seconds,
then attempts to restore and verify the backup even on a capture error.
Keep the backup until the final verification passes. Process termination,
power loss or a disconnected probe can prevent restoration. In that case,
stabilize the connection and follow the [flash and verify instructions](../hardware.md#program-an-efm8sb1)
with the saved HEX.

## Simulator verification

```sh
go test -count=1 ./...
DJNZ51_DIFF_SEED=1 DJNZ51_DIFF_ROUNDS=64 go test -tags s51 -count=1 -run TestS51Instructions ./internal/emu
DJNZ51_CHROME=google-chrome go test -count=1 ./internal/listing
```

The default suite checks arithmetic flags, packed decimal corrections,
interrupt priority, timing and compiled images. Mailbox tests start with
dirty RAM and allow 4,194,304 steps per startup or command. This catches
initialization errors and bounds loops independently of host speed.

The `s51` build tag enables only the randomized CPU comparison. It runs
single instructions against the external `s51` executable, selecting its
8052 model for upper RAM. On Ubuntu 26.04, install the same compiler,
MCS-51 libraries and simulator as the differential CI job with
`sudo apt-get install sdcc sdcc-libraries sdcc-ucsim`.
Set `export DJNZ51_S51=/usr/bin/ucsim_51` before running the comparison.
On macOS, `brew install sdcc` supplies `s51` on `PATH`, the default.
Each seed covers all documented encodings. The default
is four consecutive seeds starting at 1. Replay a failing seed with
`DJNZ51_DIFF_SEED=N DJNZ51_DIFF_ROUNDS=1`. Each case checks the PC, ticks, IRAM,
SFRs and a selected external byte. Every fourth seed biases inputs toward
rare branch outcomes and page boundaries.

The generator avoids device side effects and undefined division results.
Several address and register edge cases use dedicated architecture tests. On s51 0.9.9, PUSH SP
stores the old SP and a direct PSW write can leave parity stale. The Go
CPU increments SP before fetching the pushed byte and recomputes P from
the accumulator at instruction boundaries. The randomized comparison keeps
indexed code sums within 16 bits because s51 can return zero or report a
17-bit target on overflow. Separate tests check that MOVC and JMP wrap
at 64 KiB, including the MOVC case found with seed 160. See the
[8051 instruction manual](https://www.microchip.com/content/dam/mchp/documents/OTH/ProductDocuments/UserGuides/doc4316.pdf)
and the [CPU tests](../../internal/emu/cpu_test.go).

The browser test runs a generated listing in a temporary Chrome profile.
It checks register decoding, SFR page changes, breakpoints and profiling.
Set `DJNZ51_CHROME` to the executable name or path.

### Rebuilding the offline simulator

Ordinary builds embed the checked-in assets. When editing the CPU,
profiler, peripheral models or browser bridge, regenerate them from the
repository root with the Go, TinyGo and Binaryen versions in [`.tool-versions`](../../.tool-versions).
Set `WASMOPT` explicitly so TinyGo uses the pinned Binaryen optimizer
even when its own distribution bundles a different version.

```sh
mise install
version=$(awk '$1 == "aqua:WebAssembly/binaryen" {print $2}' .tool-versions)
binaryen=$(mise where aqua:WebAssembly/binaryen)
export WASMOPT="$binaryen/binaryen-version_$version/bin/wasm-opt"
mise exec -- go generate ./internal/peripheral ./internal/listing
DJNZ51_CHROME=google-chrome mise exec -- go test -count=1 ./internal/listing
```

Commit the generated CPU and [peripheral modules](simulator-plugins.md)
with the source. The generator also supplies TinyGo's matching JavaScript
runtime for embedded Go applications and the Go and TinyGo license
notices for offline listings. When changing TinyGo versions, check the
[TinyGo notice](../../internal/listing/websim/LICENSE.tinygo) against the release.

## Interrupt checks

The [Go simulator](../simulator.md) runs the preemption tests as part of
the default suite.

The live test raises TF0 with two foreground calls active. It checks the
saved PC, deliberately overwrites each saved register inside the wrapper's
call, and verifies all 13 foreground values on return. It checks the
measured peak against the save list and the reserved bound. The guard byte
above that peak remains intact. Raising TF1 during the timer 0 helper
checks that the pending timer 1 handler sees the completed update.

`TestPreemptLiveFrames` runs two siblings that share frame storage and
each call the same leaf twice. It raises TF0 at 32 instruction offsets
from each call entry, including offsets that reach the caller after a
return. The saved PC identifies the actual interruption point. The test
compares the foreground frames and registers before and after the handler,
checks stack balance and the guard byte, and compares the foreground and
timer results with Go calculations. It runs with both direct and upper
IDATA stacks. Each layout exercises a plain handler and a handler marked
`[[djnz51::hot]]`. The latter also checks the unrolled shift result after
each interrupt.

The atomic tests inject a timer request at each instruction boundary of a
foreground fetch-add and a second timer request throughout a handler.
They check both serialization orders, the saved enable bit, and delivery
of a pending equal-priority interrupt after the first return.

`TestNestedBanks` raises a high-priority timer at every instruction boundary
in a low-priority handler, including bank switches, inline assembly,
atomic updates and return sequences. It exercises all four bank choices
in both vector modes, checks register restoration and tracks the stack.

`TestFourPriorities` uses a synthetic profile with two priority registers
to exercise four simultaneously active handlers, including a bank 0
fallback with all three private banks in use. This fixture is for testing
the compiler and simulator and is absent from the list of shipping devices.

Additional tests check vector bytes, both code origins, deterministic
binding order, illegal call graphs and the exact direct RAM boundary.

## Arithmetic and library costs

```sh
go test -count=1 -v ./internal/mcs51 \
  -run 'Test(TargetFacilities|ByteTransferCosts|NopSequence|LongLong.*|.*Variadic.*)$'
go test -count=1 -v -run TestFloatTemperature ./internal/mcs51
```

## Compare with Keil

Keil comparisons are optional. **Supply your own licensed copy of Keil
C51** for `bench reference` and `bench random` with `-keil` or `-keil-size`. Use an evaluation
installation only within its license and tool limits. This project does
not distribute Keil tools, headers, libraries or reference builds.

The runner uses Wine to execute Keil tools and expects code at
`0x0800`. It may reject builds with a different code origin.
Set `DJNZ51_KEIL_BIN` to the directory containing
`C51.exe`, `BL51.exe` and `OH51.exe`. Put `wine` on PATH or set `DJNZ51_WINE`
to the executable. The default Wine prefix is `.bench/wine`. Set
`DJNZ51_WINEPREFIX` to use a different prefix.

```sh
export DJNZ51_KEIL_BIN="/path/to/Keil/C51/BIN"
# If wine is outside PATH, also set DJNZ51_WINE=/path/to/wine
```

Run these commands from the repository root. The runner copies the shared
`internal/cpp/include/stdint.h` into each reference build and includes it
in the source hash. Regenerate the reference when inputs change.
Otherwise `compare` reuses the selected local build.

```sh
go run ./cmd/djnz51 bench reference debounce
go run ./cmd/djnz51 bench compare debounce
go run ./cmd/djnz51 bench reference pixels
go run ./cmd/djnz51 bench compare pixels
go run ./cmd/djnz51 bench reference sampling
go run ./cmd/djnz51 bench compare sampling
go run ./cmd/djnz51 bench placement sampling
go run ./cmd/djnz51 bench reference format
go run ./cmd/djnz51 bench compare format
go run ./cmd/djnz51 bench reference combined
go run ./cmd/djnz51 bench compare combined
```

After establishing all five references, run `go run ./cmd/djnz51 bench release`
with `DJNZ51_REFERENCE` unset. It fails on incorrect traces, missing references
or any image beyond the 5% ceiling. It checks both code origins, including
the [speed-focused sampling build](../speed.md).
Run the live Go suite separately for interrupt and memory pressure tests.

Each reference build gets a new directory under `.bench/`. The runner
selects the smallest successful image, preferring SPEED on ties. Compare
runs both djnz51 layouts, validates the saved manifest and reruns the reference
trace. An incorrect or unscored run returns an error. A correct over-budget
run prints its status and succeeds so experimental builds can be measured.
Use `-trial` on the compiler to reproduce the comparison origin manually.

To run `compare` with a reference built elsewhere,
set `DJNZ51_REFERENCE` to a directory containing the matching `manifest.json`,
`test.hex` and `TEST.M51`. Only use trusted artifacts. The hashes detect
stale inputs and mixed builds.

## Compiler resource measurements

Build a standalone compiler and run the generated channel workload on
macOS or Linux with Python 3. Each row measures a separate process. Change
the channel count to scale the number of single-use helpers.

```sh
go build -o /tmp/djnz51 ./cmd/djnz51
python3 benchmarks/rebuild/measure.py /tmp/djnz51 96 --verify
```

Each edit starts from a copy of the same cold build cache. Verification
compares HEX, map and text listing against an empty-cache build. The JSON
rows include process CPU seconds, elapsed seconds, peak resident bytes,
flash payload bytes and RAM and stack accounting. Add `--html` to include
HTML generation and comparison. Use `--cache-matrix` to verify each edit
with warm, empty and disabled persistent caches on identical source files.
This sets `DJNZ51_CACHE=off` for the disabled runs. Within-process reuse
remains active. Leave `FRESH_GOMAXPROCS` unset for timing comparisons or
set it to vary the worker count on fresh and disabled verification runs.

For a longer cache-history check, run the same compiler twice or compare
two builds. The first compiler links each input with an empty cache and
four workers. The second keeps one cache, cycling through the requested
worker counts. The script checks all four artifacts byte for byte across
128 combinations of seven edits, then revisits eight earlier inputs.
Change `--seed` to vary their order.

```sh
python3 -B benchmarks/rebuild/history.py /tmp/before /tmp/djnz51 --channels 96 --workers 1 4 8
```

Set `DJNZ51_STATS=1` on a normal compile to print the compiler counters
to stderr. Stage durations in milliseconds are cumulative across workers
and include nested stages. Allocated bytes and objects count all allocations, including
reclaimed storage. Use a Go heap profile for live allocations.

The `register_keys`, `score_keys` and `layout_keys` stages measure
fingerprint construction before register optimization, before outlining
and during layout respectively. The corresponding `*_reuse` counters distinguish results
read from the project record (`previous`) from results already available
in this process (`local`). A promoted record counts as local on later hits.
Layout reuse includes size cutoffs. Score reuse counts matching probe scores
and bounds even when a bound cannot prune the candidate. The `order_search`
stage measures routine clustering sweeps on layout misses.

For `selection_reuse`, a local hit uses a plan built or being built in
this process. A previous hit replays instruction windows with new
emitters and the current source references. The same counts are available
as `selection_hits` and `selection_replays` respectively. The
`lowering_hits` counter records each reuse of a function's machine
instructions in this process. For `bound_reuse`, local hits use in-memory
function summaries and previous hits decode saved summaries (also
counted in `bound_reused`).

The `cleanup_reuse` counters measure final register and peephole sweeps
within one build. `eligible_nodes` counts assembly nodes in functions
checked for reuse. `stable_nodes` counts the subset in matching functions
that need no further rewrites. Both include labels and call sites. These
counts describe coverage. Use the `registers` stage and wall time to
measure the savings.

Compare a literal edit with a control-flow edit. A literal can preserve
the survey cost even when the output bytes change. A new branch can
invalidate every saved assembly result while leaving thousands of
instruction windows reusable. In that case, compare warm and disabled
times to measure the cost of building keys. Check the listing and HTML
as well as the image, since reused windows still need current source
locations.

CI runs the 96-channel comparison with `GOMEMLIMIT=512MiB`. This soft
runtime limit exercises worker selection and garbage collection. Check
`rss_bytes` separately for process memory. To test a different degree of
parallelism, set `GOMAXPROCS` and compare the per-case HEX hashes.

For a paired comparison, run the command at 96 and 192 channels at
least three times each. Keep the compiler, worker count and runtime
memory limit fixed. Divide each fresh edit time by its paired warm time
before taking the median. Report wall times as well, since improvements
to candidate evaluation can speed up both builds. Compare the HEX hashes
with a separately built reference revision to catch changes shared by
both paths.

The `skipped_candidates` counter counts inlining alternatives omitted
before placement by replaying an entire round or sampling similar
helpers in the first round. The `rejected_by_path`
counter measures individual RAM placements ruled out by rechecking
a call path, including paths from other candidates in the same build.
One candidate may need several placement attempts as locals spill.

Read `bound_reused` alongside `candidates` and the outline and page call
counts. The distinct edit introduces a new immediate. The constant edit
collides with another channel's immediate. The body and header cases
change control flow and a shared threshold respectively. The
`--verify` checks also require every semantic edit to affect the HEX and
unchanged, line-only and table-only edits to skip candidate generation.
CI sets `GOMAXPROCS=4` and `FRESH_GOMAXPROCS=1` to compare worker counts.
Leave the second variable unset for timing comparisons.

A reused bound avoids a local analysis. A rejection counted by
`rejected_by_score` avoids outlining and layout after candidate emission.
Neither counter measures whole candidates avoided. Compare candidate
counts across compiler versions on the same input to see that effect.

Each candidate ends in one of four counters. `emitted` counts completed
images, `probe_hits` counts comparisons using a cached size and fit result,
`pruned` counts trials abandoned for lack of improvement, and `failed`
includes infeasible placements. Rebuilding a selected probe counts as
a separate candidate. `placed` counts candidates reaching lowering, while
`placement.calls` includes retries. Selection is part of placement, and
page search is part of linking. `analysis` times source indexing and
initial evaluation. `read_bytes` and `written_bytes` count cache entry
traffic including checksums. `cache_bytes` measures the resulting files.

## Structured differential campaigns

Build the [worker](../../cmd/hunt/main.go) with
`go build -o /tmp/djnz51-hunt ./cmd/hunt` on macOS or Linux.
The worker checks two equivalent source forms against an independent Go
calculation on all 256 byte inputs. It records six observations per input.
The families are `cells` (aliased byte and bit-field updates), `rows`
(callback slots and row pointers), `live` (word arithmetic across loops
and calls), and `table` (strings, designators and page boundaries).
Use LB targets for the 520-byte table family.

Try a small sample with the [Python 3 driver](../../scripts/hunt.py)
before starting a longer run. Check the error counts and the
`results.jsonl` log in the chosen directory.

```sh
python3 scripts/hunt.py /tmp/djnz51-hunt .bench/cells-check --count 4 --seconds 30
```

For a larger run across compiler settings, choose a separate directory.

```sh
python3 scripts/hunt.py /tmp/djnz51-hunt .bench/cells-night \
  --family cells --seed 50000 --count 10000 --seconds 3600 \
  --mode normal,trial,baseline,registers,inline,nested,no-peephole,no-outline,plain,DATA,IDATA,XDATA
```

Repeat the same command to resume. The manifest checks the binary hash,
family, seed and configurations. Increase count or seconds to extend a
run. Each worker has a timeout and the campaign limits artifact storage.
Avoid simultaneous writers to one campaign directory.

The JSONL log records the exact worker command, source hashes, image sizes,
response counts, simulation time and new adjacent IR operation pairs.
Half the seeds explore fresh genes. Half mutate retained genes that exposed
new pairs. This guides generation through observed IR combinations.
It does not measure optimizer rule coverage. Count unique source hashes
separately from seeds, builds and responses.

A failed worker retains source units, expected observations and available
images and listings. Wrong answers additionally retain actual observations
and IR. To replay, copy its logged command with a fresh output directory.
The worker accepts the recorded parent genes, so replay does not depend on
the adaptive corpus. Failure grouping limits duplicate artifacts, but
requires manual diagnosis before treating grouped failures as one defect.
The structured worker currently requires manual source reduction.
The [`bench random` runner](#replay-a-failure) also supports automatic
history and source reduction for selected families.

Run `DJNZ51_TEST_CLANG=1 go test ./internal/bench -run TestHunt` to check
both spellings with native Clang as well as the simulator. These kernels
use unsigned word truncation and avoid host layout assumptions.

Use a small fixed corpus on commits, fresh seed ranges overnight and larger
weekly runs across compiler configurations. After frontend changes focus
on rows and table, generated valid/invalid C11 pairs and parser fuzzing.
After optimizer changes focus on cells and live plus existing random
families and incremental cache tests. Consult the [historical bug inventory](historical-bugs.md#probe-inventory)
for new mechanisms and keep deliberate defect injection isolated from
production commits.
