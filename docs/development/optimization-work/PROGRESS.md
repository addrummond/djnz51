# Progress

**Campaign complete.** The results below compare `1c85b7e` with `189e563`.
For a new pass, record the new deadline and clean starting HEAD above this handoff.
Keep the previous numbers as historical context and remeasure the baseline.

## Suggested next pass

- Start with a multi-file application such as a packet parser with a state
  struct, a byte reader and a dispatcher. Check whether helper calls spill
  arguments, reload fields or repeat checks across module boundaries.
  Compare valid, truncated and malformed packets against independent
  expected outputs. Reduce a measured cost to a probe before editing the compiler.
- Look for a public reproducer of the extra firmware frame byte by comparing
  maps from `189e563` and its parent. Check whether reallocating temporaries
  preserves the 16-byte flash saving. Track the full image and stack.
- Compare a shared header edit with a separate edit in one C file.
  The previous 41.77% incremental improvement covers one edit. If timing
  varies by edit, inspect cache hits and layout candidate counts in separate
  diagnostic runs before adding search trials.

## Cumulative comparison

The compiler at `189e563` saves **31 flash bytes** on the private
firmware, uses one extra byte for frames and leaves stack size unchanged.
Median cold and edited builds were about 15 seconds faster each.
Nine of sixteen public programs shrank. None used more flash, RAM or stack.

### Firmware

Built both binaries from clean detached checkouts of `1c85b7e` and
`189e563` with Go 1.26.11 on Linux amd64. Verified the embedded Git
revision and clean status of each binary with `go version -m`.
Both compilers used the same private firmware revision and configuration
change. The measurements below describe that workload. Use the public
example in the [benchmark guide](SPRITES.md#reproduce-the-build-comparison)
to exercise the procedure and collect a separate baseline.
The runner reads the sorted C translation units together, sets
`GOMAXPROCS=4` and isolates each cold cache. Cold here means an empty
compiler cache. The host filesystem cache was left in place.

Six pairs ran sequentially without concurrent tests, alternating which
compiler ran first, starting with the candidate. The table gives medians
for original → candidate. CPU is process user plus system time.

| Build | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 64.165 → 49.089 | −23.50% | 221.45 → 169.93 | 552 → 527 |
| Unchanged | 0.301 → 0.297 | −1.42% | 0.432 → 0.422 | 59 → 58 |
| Edit | 35.913 → 20.910 | −41.77% | 125.99 → 71.88 | 500 → 477 |
| Edit fresh | 64.478 → 49.214 | −23.67% | 221.30 → 169.84 | 532 → 526 |

Cold, edit and fresh edited builds were faster in all six pairs. Unchanged
builds had outliers on both sides. Twelve extra alternating pairs, each
from a copy of the corresponding compiler's cold cache, took 0.2876 →
0.2906 s (+1.05%). The small difference changed direction. No consistent
slowdown crossed the [review threshold](BRIEF.md).

Both firmware inputs used 6,560 → 6,529 flash bytes, 122 → 123 RAM and
31 → 31 stack. On the unedited input DirectEnd remained 56, IndirectEnd
186, ExternalEnd 0 and StackBase 128. The frame high-water mark accounts
for the extra RAM byte. The two versions emitted different code. Each
version produced one consistent HEX per input across all six runs. Each
live edit changed the image. Within each run the clean and incremental
HEX, map and listing matched for the corresponding input. These checks
also passed when comparing the final compiler's single-worker and
four-worker cold and edited builds in the same directory with independent
caches. Firmware behavior on hardware remains untested.

### Public SB1 images

Run `python3 benchmarks/rebuild/compare_images.py BEFORE AFTER` with the
two compiler binaries. Sizes count all linked Intel HEX data bytes,
including startup and tables. RAM and stack come from the map. Values
without arrows stayed equal.

| Program | Flash bytes | RAM bytes | Stack bytes |
| --- | ---: | ---: | ---: |
| debounce | 64 | 13 | 2 |
| sampling | 322 | 25 | 2 |
| primes | 314 → 309 | 32 | 12 |
| filter | 621 | 52 | 10 |
| temperature | 585 | 48 | 12 |
| jpeg_block | 88 → 80 | 18 | 2 |
| png_row | 64 → 52 | 14 | 2 |
| cubic_midpoint | 200 → 127 | 35 | 8 |
| fractional_step | 166 → 47 | 20 → 18 | 8 → 2 |
| frame_tag | 83 → 63 | 17 | 8 → 2 |
| window_flags | 61 → 56 | 16 | 8 |
| sector_offset | 134 → 71 | 26 → 22 | 2 |
| sample_packet | 43 → 35 | 14 | 2 |
| format | 260 | 37 | 10 |
| pixels | 136 | 12 | 2 |
| combined | 417 | 117 | 10 |

StackBase, DirectEnd, IndirectEnd and ExternalEnd were identical between
versions for each public program. With independent caches and a fixed
output path, the final compiler produced identical HEX, map and listing
files at one, four and eight workers for all sixteen programs.

The JPEG and PNG examples adapt stb_image and the cubic example adapts
stb_truetype. Each C file records its source, version, public domain
option and simplifications. These are focused examples. Their large
percentage savings should not be extrapolated to arbitrary firmware.

### Verification and follow-up

The interrupted Go suite was rerun successfully. On the final compiler,
`mise exec go@1.26.11 -- go test -count=1 ./...` and
`mise exec go@1.26.11 -- go vet ./...` passed. Focused race tests passed
for page placement, interrupts, arithmetic selection, parallel search,
cache handling and incremental survey. A shuffled run of twenty simulator
tests under the race detector also passed with seed 63000. A second
shuffled race check covered twelve search, cache, interrupt and arithmetic
tests at `-cpu=1,4,8` with seed 649.

The final clean binary passed 2,250 generated programs. Run
`djnz51 bench random -family NAME -seed 63000 -count 250`
for each of arithmetic, alias, expression, mutation, pressure,
promotion, signed, variadic and wide. The six-pair shell example in
SPRITES.md passed with a disposable two-input project.

The correctness checks used simulation. No board test, Keil comparison
or target cycle benchmark was performed. Before deploying, exercise the
changed firmware on the target, especially interrupt behavior and timing.

## Starting point and measurement procedure

- Branch `codex/compiler-optimization-work` starts at `1c85b7e`.
- The pinned Go 1.26.11 compiler builds djnz51. Baseline smoke and vet
  passed. The interrupted suite passed on retry with the system Go.
- Firmware flags were `-target efm8sb10f8g -DNDEBUG -Iinc -html`.
  The first build overlapped tests and was excluded from the timing baseline.
- `benchmarks/rebuild/firmware_measure.py` copies a firmware checkout into a private temporary directory, measures cold, unchanged and edited builds using isolated caches, and compares the edited build with a clean build. It requires an explicitly specified live source edit; do not commit private source or measurement artifacts. Run measurements in isolation and compare repeated paired runs across compiler revisions.
- The first isolated four-worker run took 65.61 s cold, 0.33 s unchanged,
  38.88 s after the configuration edit, and 70.61 s
  for a fresh edited build. HEX, map and listing matched within each pair.
  Repeat paired runs before judging regressions.
- The unsigned product candidate reduced SB1 images from 40 to 35 bytes
  for multiplication by 4 and 47 to 28 for multiplication by 256.
  The stb_image JPEG block example went from 88 to 80 bytes with 8 bytes
  of globals and 2 bytes of stack in both builds. Compile each C file with
  `-target efm8sb10f8g -html` and count the linked HEX data bytes.
- The staged candidate passed the full pinned Go suite and vet, including
  simulator probes for all 16 word powers of two (256 inputs each),
  1,024 JPEG offsets, signed and narrow values, and reuse of live inputs.
- Rejected the first approach, which triggered the separate arithmetic
  simplification search. In a screening pair the cold build rose from
  62.81 to 96.25 s, edit from 34.96 to 54.26 s, and clean edited from
  64.86 to 98.66 s despite identical HEX. Stopped further repetitions.
- Folding products before inlining and selecting shifts unconditionally
  in the backend both cost about 80 s cold. The staged backend keeps
  ordinary word products during the inlining search and tries shifts
  alongside word subtraction on the winning graph. Multiplication by
  512 now costs 29 bytes including startup, down from 47.

## Staged word products

Three isolated pairs with Go 1.26.11 on Linux amd64, GOMAXPROCS=4,
comparing the original compiler to staged word products. Candidate first,
baseline first, candidate first. All runs used the same configuration
edit. Each row gives medians for baseline → candidate.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 66.279 → 65.888 | −0.59% | 227.63 → 227.39 | 537 → 542 |
| Unchanged | 0.348 → 0.338 | −3.14% | 0.526 → 0.519 | 60 → 60 |
| Edit | 37.622 → 38.286 | +1.76% | 129.05 → 132.09 | 492 → 495 |
| Edit fresh | 65.727 → 65.328 | −0.61% | 225.45 → 227.23 | 541 → 548 |

The first candidate unchanged build took 2.134 s wall and 0.522 s CPU.
The repeats took 0.338 and 0.318 s. All three observations are included.
No median exceeded the review threshold. Three pairs cannot rule out
small regressions. HEX was identical between compilers for both inputs.
Each run matched HEX, map and listing for clean and cached builds of
the same input. These are host measurements and simulator checks only.

## Power-of-two quotients

The nonnegative word divide by 256 fell from 61 to 27 linked bytes.
The reduced stb_image PNG row example went from 64 to 52 bytes with
RAM and stack unchanged at 14 and 2 bytes. The simulator checked
all 65,536 widths. Generated 16-, 24-, 32- and 64-bit probes check
full and truncated results. A 32-bit divide by 512 exposed a register
overlap error in the prototype. The selector now requires distinct
storage when skipping a whole byte. Negative dividends keep division.

Always enabling the shift increased firmware flash from 6,560 to 6,576
bytes and RAM from 122 to 123. Deferring the decision in staged builds
restored the original HEX for both inputs. All 24 builds used 6,560
bytes of flash, 122 RAM and 31 stack. Same three-pair methodology as
above, comparing the original compiler against both optimizations.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 65.338 → 51.329 | −21.44% | 225.94 → 177.09 | 542 → 525 |
| Unchanged | 0.495 → 0.462 | −6.78% | 0.482 → 0.478 | 60 → 60 |
| Edit | 37.840 → 22.119 | −41.55% | 129.52 → 74.51 | 497 → 456 |
| Edit fresh | 66.101 → 50.808 | −23.14% | 227.98 → 176.10 | 560 → 512 |

The first unchanged candidate run took 1.259 s. The next two took
0.448 and 0.462 s. Treat unchanged timings as noisy. The results
describe this checkout, edit and host only.

In a separate diagnostic pair with `DJNZ51_STATS=1`, cold layout candidates
fell from 3,649 to 2,752. After the edit, probe hits rose from 1,536 to
2,304 and emitted candidates fell from 1,731 to 165. All four images
matched the respective timing-run hashes. The final pinned Go suite and
vet passed. The earlier selection prototype also passed 20 generated
programs each from the arithmetic, wide and promotion families at seed
31731. Next investigate signed quotient rounding and compare public
workloads for size changes.

## Signed quotients

The first conditional bias prototype failed the narrowed 2 / 2 case.
Using the sign bit for halving and a sign mask for larger divisors passed
the full Go suite and vet. Tests cover signed minima, odd negatives, full
and truncated results at 16, 24, 32 and 64 bits, and 6,561 signed cubic
control-point combinations. Additional simulator checks with bench random
passed 50 programs per family (signed, promotion, wide, seed 521040).

Run `python3 benchmarks/rebuild/compare_images.py BEFORE AFTER` with
compiler binary paths. Against 1c85b7e, linked SB1 flash fell from 200 to
127 bytes for the adapted stb_truetype cubic midpoint, 88 to 80 for JPEG
and 64 to 52 for PNG. Debounce, sampling, primes, filter, temperature,
format, pixels and combined were unchanged. None used more RAM or stack.

The three new pairs use bad4ef9 as the control to isolate signed division.
The firmware HEX matched for each input. All edited incremental outputs
matched clean builds. Timings include normal host variation, particularly
for unchanged builds. Edited CPU time barely moved despite lower wall time.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 50.262 → 49.248 | −2.02% | 174.74 → 170.76 | 522 → 514 |
| Unchanged | 0.357 → 0.310 | −13.24% | 0.448 → 0.448 | 60 → 59 |
| Edit | 22.113 → 21.124 | −4.47% | 71.87 → 71.85 | 443 → 460 |
| Edit fresh | 50.617 → 49.458 | −2.29% | 176.96 → 172.70 | 512 → 515 |

Next investigate signed remainder, including nonzero negative residues,
exact negative multiples and truncated consumers.

## Signed remainders

The generated fixed-point step example went from 166 linked bytes at
1c85b7e to 116 at a30663b and 47 with the signed mask. RAM went from
20 to 18 bytes and stack from 8 to 2 relative to the original. All
65,536 inputs passed in simulation. The additional 120 signed, mutation
and pressure cases (40 per family, starting at seed 34199), full Go tests
and vet passed. The other eleven linked workloads matched a30663b in
flash, RAM and stack.

Three isolated pairs against a30663b, same edit and configuration.
HEX matched across compilers. Clean and incremental output checks passed.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 49.813 → 50.960 | +2.30% | 174.28 → 174.84 | 521 → 527 |
| Unchanged | 0.319 → 0.336 | +5.54% | 0.426 → 0.512 | 58 → 58 |
| Edit | 21.127 → 22.114 | +4.67% | 72.45 → 74.58 | 481 → 481 |
| Edit fresh | 51.094 → 50.443 | −1.27% | 175.49 → 173.30 | 520 → 509 |

Rechecked the two noisy cases with six alternating pairs per case. Copy
each compiler's own cold cache before every sample, using the same source
directory and the same cache destination. Median unchanged builds were
0.2889 → 0.2893 s (+0.12%) and edits 21.134 → 21.473 s (+1.60%).
HEX, map and listing matched for each input. A small edit slowdown remains
possible. Next examine byte and word comparison sequences.

## Multi-byte equality and sentinel checks

Against 23b5fa2, early exits saved 2–23 linked bytes across 24 generated
comparisons (16-, 32- and 64-bit operands, dense and sparse literals,
variable pairs, branches and stored results). The first version increased
primes by 6 bytes because three sentinel checks lost a shared sequence.
Combining all-ones checks with AND and complement brought primes from
314 to 309 bytes. The generated frame_tag example went from 83 to 63
bytes and stack from 8 to 2, with RAM unchanged at 17. The other eleven
programs in benchmarks/rebuild/compare_images.py retained their flash,
RAM and stack sizes.

Simulator tests cover each bit position, both outcomes, sparse constants
and a required volatile increment. Go 1.26.11 tests and vet passed, as
did 40 random programs per family (wide, mutation, alias and promotion,
seed 314159). Three alternating pairs against 23b5fa2 gave the same HEX
for each input and matching incremental and clean outputs. Firmware
used 6,560 flash, 122 RAM and 31 stack bytes.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 51.827 → 50.274 | −3.00% | 177.80 → 174.08 | 518 → 517 |
| Unchanged | 0.311 → 0.326 | +4.75% | 0.443 → 0.457 | 58 → 59 |
| Edit | 21.486 → 22.025 | +2.51% | 73.78 → 74.35 | 478 → 466 |
| Edit fresh | 50.039 → 50.981 | +1.88% | 175.17 → 174.49 | 521 → 528 |

The unchanged control ranged from 0.302 to 0.542 s. In six additional
alternating pairs with independent copies of the cold caches, unchanged
builds took 0.3025 → 0.2940 s (−2.79%). Edits took 21.509 → 22.274 s
(+3.55%). Both rounds suggest a small edit cost below the review threshold.
The warm recheck matched HEX, map and listing across compilers for each
input. Next measure stored results of ordered comparisons.

## Stored results of ordered comparisons

Against ed5efb8, 40 generated comparisons saved 1–5 linked bytes each.
The window_flags alarm example went from 61 to 56 bytes, with RAM 16
and stack 8. The other thirteen public programs retained all three
sizes. Simulation checked every signed word against four threshold
pairs and 121 unsigned 64-bit pairs. TestCarrySelection caught an extra
subtraction in the prototype. Inverting carry directly passed that test
unchanged and saved another byte in window_flags.

The first firmware pair showed why the selector needs staging. Eager
selection gave 6,547 flash and 123 RAM bytes but cost 90.665 vs 50.320 s
cold and 47.893 vs 21.027 s edited. Stopped repetitions and deferred
selection to the winning graph in staged builds. This gave 6,556 vs
6,560 flash bytes. RAM rose from 122 to 125 (DirectEnd 56 → 59).
Stack stayed at 31 bytes with base 128, IndirectEnd 186 and ExternalEnd
0 on both inputs. The firmware images changed. Within each compiler,
cached and clean HEX, map and listing agreed for both inputs.

Three alternating pairs against ed5efb8 with the same live edit and
four workers gave these medians.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 50.015 → 50.384 | +0.74% | 173.14 → 174.78 | 525 → 518 |
| Unchanged | 0.324 → 0.324 | −0.02% | 0.490 → 0.478 | 59 → 59 |
| Edit | 22.017 → 22.276 | +1.18% | 74.89 → 72.34 | 463 → 462 |
| Edit fresh | 51.704 → 50.221 | −2.87% | 178.85 → 175.24 | 517 → 516 |

One unchanged control took 0.782 s. Six extra alternating pairs from
copies of each compiler's cold cache gave 0.3139 → 0.3106 s (−1.06%).
The small edit increase was accompanied by lower CPU use and the
direction reversed in two of three pairs. Full Go tests and vet passed,
including a test of selection on the winning graph. Random tests passed
60 programs per family (signed, promotion, wide, pressure, expression,
seed 37403). Next examine whether alternative register choices on the
same graph can recover the three direct RAM bytes.

## Combining interrupt bank storage and compact arithmetic

The 1f8962d firmware winner used compact arithmetic. The previous
layout put three objects in spare interrupt registers. Trying both
together restored all three slots. The first implementation ran the
full page search on the extra candidate and used 6,543 flash bytes.
Three pairs against 1f8962d showed a 3.88% cold and 7.20% edit cost
(20.766 → 22.261 s edited). Held back the extended search.

Using ordinary page placement for the extra candidate gave 6,556 →
6,545 bytes of flash and 125 → 122 RAM. DirectEnd fell from 59 to
56. Stack remained 31 bytes with base 128, IndirectEnd 186 and
ExternalEnd 0. All fourteen public workloads retained their linked
sizes, RAM and stack. A new synthetic interrupt test exercises the
combined layout directly, injecting a timer interrupt at each boundary
through a volatile load, division and store. An implicit R0 access in
an alternative sequence rules out that slot.

Three alternating pairs against 1f8962d, same firmware and edit.
The images changed across compilers. Each compiler's cached builds
matched the corresponding clean HEX, map and listing.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 49.490 → 49.605 | +0.23% | 173.45 → 172.95 | 531 → 516 |
| Unchanged | 0.687 → 0.312 | −54.61% | 0.444 → 0.454 | 59 → 59 |
| Edit | 21.001 → 21.376 | +1.79% | 71.73 → 71.76 | 460 → 488 |
| Edit fresh | 50.721 → 50.854 | +0.26% | 174.30 → 172.38 | 527 → 516 |

Unchanged control runs ranged from 0.327 to 0.955 s. Six extra
alternating pairs from separate copies of each cold cache gave
0.3065 → 0.3034 s (−1.03%) unchanged and 21.885 → 21.327 s (−2.55%)
edited. Treat the large apparent unchanged improvement as noise.
Go 1.26.11 full tests, vet and focused bank and arithmetic tests
under the race detector passed. Next investigate repeated helper
placement work across page searches to reduce build time.

## Sharing helper placement across page searches

Place and relax the alternative helper order once for all bias trials.
Keep both starting orders read-only and give each trial private buffers.
BenchmarkRefinedHelperPlacement (three 400 ms samples per compiler,
same test with the original pages.go via Go overlay) took 32.36 → 21.59
ms per operation at the median. Its four encoded calls were checked
against offset 9. Parallel, cached and serial images, symbols and listings
agreed. Focused page tests under the race detector, full Go tests and
vet passed. All fourteen public linked sizes, RAM and stack stayed equal.

Three alternating firmware pairs against 3ce7ccc. Same edit and settings.
Both HEX images matched across compilers. Each incremental build matched
its own clean artifacts. Firmware stayed at 6,545 flash, 122 RAM and 31
stack bytes.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 51.716 → 51.053 | −1.28% | 174.20 → 176.79 | 533 → 521 |
| Unchanged | 0.323 → 0.334 | +3.38% | 0.470 → 0.430 | 59 → 58 |
| Edit | 22.256 → 21.961 | −1.32% | 75.73 → 74.40 | 488 → 504 |
| Edit fresh | 51.573 → 50.652 | −1.79% | 178.62 → 176.29 | 526 → 534 |

Map and listing hashes varied with temporary source directories even for
the same compiler. Repeated in a common directory, with separate caches.
HEX, map and listing matched across versions for both inputs. Six extra
alternating pairs gave 0.2962 → 0.3054 s (+3.11%) unchanged and 21.673 →
21.468 s (−0.94%) edited. The small wall time differences are inconclusive
for the whole firmware. Next investigate wider unsigned products.

## Wide unsigned products

Against 01e3c97 the sector_offset example went from 134 to 71 flash
bytes and 26 to 22 RAM bytes with 2 bytes of stack. The other fourteen
public examples retained their sizes. Generated full-width unsigned
products used factors 2^k for k = 1, 2, 7, 8, 9, 12, 15, 16 and the
top two bit positions of each 24-, 32- and 64-bit type. Twenty-seven
images saved 13–121 flash bytes. Kept the existing doubling sequence
after a prototype grew the 32-bit case by one byte. All three doubling
images then matched the control sizes. RAM and stack never increased.

The simulator checked ten values at each of 120 bit positions,
9,216 sector offsets, narrow inputs, truncated results, reuse of a
live operand and a non-power with high bits set. Full Go tests, vet
and 600 generated programs passed (arithmetic, promotion, wide,
pressure, expression and mutation, 100 each starting at seed 52200).

Three alternating pairs against 01e3c97, same firmware and edit. HEX
was identical across compilers for each input. Cached artifacts matched
the corresponding clean builds. Firmware stayed at 6,545 flash, 122 RAM
and 31 stack bytes.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 50.542 → 50.280 | −0.52% | 174.16 → 175.04 | 525 → 517 |
| Unchanged | 0.303 → 0.342 | +12.85% | 0.442 → 0.434 | 58 → 58 |
| Edit | 21.885 → 21.663 | −1.01% | 74.46 → 73.87 | 485 → 468 |
| Edit fresh | 50.054 → 50.081 | +0.05% | 173.03 → 173.46 | 524 → 536 |

Six more unchanged pairs starting with copies of each compiler's own
cold cache gave 0.2900 → 0.2926 s (+0.91%), including a 0.537 s
candidate observation. The initial 39 ms increase did not persist.
Next check explicit constant shifts that cross a whole byte.

## Explicit logical shifts

Against 98daba7, sample_packet went from 43 to 35 linked bytes with
14 RAM and 2 stack bytes. The other fifteen programs retained all three
sizes. A first prototype grew 30 in-place shifts by 1–5 bytes. Keeping
the existing loop when multiple bytes and multiple steps remain gave
126 smaller images (3–17 bytes saved) and 30 ties. The 156 probes cover
both directions at 16, 24, 32 and 64 bits for counts above eight with
residual shifts of one through six bits. None grew RAM or stack.

The simulator covered all 65,536 incoming packets and both full and
truncated shifts at every legal count starting at eight. Full Go tests,
vet and 500 generated programs passed (signed, promotion, wide, pressure
and expression, 100 each starting at seed 54000).

Three alternating pairs against 98daba7, same edit and settings. Both
firmware inputs fell from 6,545 to 6,529 flash bytes. The frame high-water
mark grew from 122 to 123 RAM bytes. Stack remained 31 with base 128,
DirectEnd 56, IndirectEnd 186 and ExternalEnd 0 on the original input.
The images changed across compilers. Each compiler's cached builds matched
the clean outputs for each input.

| Case | Wall seconds | Change | CPU seconds | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: |
| Cold | 48.714 → 49.611 | +1.84% | 171.62 → 171.49 | 526 → 515 |
| Unchanged | 0.308 → 0.451 | +46.68% | 0.438 → 0.426 | 58 → 58 |
| Edit | 21.171 → 20.910 | −1.23% | 71.40 → 72.15 | 476 → 491 |
| Edit fresh | 49.423 → 49.268 | −0.31% | 170.96 → 170.78 | 515 → 526 |

The first unchanged median crossed the review threshold. Twelve additional
alternating pairs using copies of each cold cache took 0.2927 → 0.2900 s
(−0.91%). Every candidate repeat was below 0.320 s. The initial slowdown
did not persist. The [cumulative comparison](#cumulative-comparison)
above covers the complete branch against 1c85b7e.
