# C2 trace experiment on EFM8SB1

Use UART for continuous output. The SB1 debug monitor did not acknowledge
either RAM read opcode while running with FPCTL zero. Status polling works
but carries no application data. The test fixture includes an eight-record
flight recorder for inspection while stopped. For stdio, choose
[semihosting](../hardware.md#semihosted-stdout) for breakpoint-driven
mailbox reads or [blocking C2D](../hardware.md#blocking-c2d-stdout)
for GPIO output on the same wire.

**These are bench experiments.** The [live trace](../../internal/probe/live_trace_test.go)
and [buffered breakpoint](../../internal/probe/hybrid_test.go) tests
contain addresses from particular linked images. Rebuilding the C files
can give different addresses and stack bounds. In particular, a fresh
`hybrid.c` build can put the trap at a different PC from `hybridTrap`.
Check the exact listing, map and test constants together before flashing.
Stop if any differ. Running a mismatched test can access the wrong
memory or leave the board halted.

* [Blocking framing](#blocking-stdout-framing) describes the compiler's C2D output.
* [Cooperative trace](#cooperative-trace-on-idle-c2d) uses a timer interrupt and GPIO.
* [Reproduction](#reproduction) covers the live-read and [flight recorder](#flight-recorder) tests.
* [Buffered breakpoints](#buffered-breakpoint-experiment) measure the cost of halting for each flush.

## Blocking stdout framing

The compiler's SB1 provider releases P2.7 for eight delay units, then
drives it low for eight and releases it for one. Each of eight bits
travels least significant first. A zero takes one unit low and three
high. A one takes three low and one high. A final one-unit low pulse
ends the last bit and the line returns high. The Pi derives the unit
from the first low pulse and checks the remaining widths within half
a unit. A complete byte takes 20 edges. A gap in GPIO event sequence
numbers invalidates the partial character.

On a Pi 3B with the SB1 at its reset clock, a 13-second capture decoded
596 consecutive bytes from a repeating 00–ff counter. With the SB1 at
the same clock and `-transport pico` at compile time, a Pico 2 captured
16,638 consecutive bytes in 30 seconds after debugger detach. The
transmitter uses six loop iterations per delay unit with Pico timing
and 96 by default. The receiver derives the unit independently for
each byte. Higher SB1 clock rates shorten both pulses and the margin
for the open-drain line to rise. Use default timing if the receiver
drops characters.

PIO1 samples GP3 while PIO0 holds the debug clock idle. DMA channel 2
drains the edge counts into a 1,024-word ring. A full ring or a stalled
PIO FIFO ends capture with an error. For flash with capture, the
probe releases reset and starts sampling in the same USB command.
The Timer 2 experiment below uses a separate protocol and decoder.

## Cooperative trace on idle C2D

The [SB1 reference manual, chapter 23](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=260)
lists device ID, revision, FPCTL and FPDAT as C2 register selections.
It documents no separate live RAM port. The SB1 shares C2D with P2.7.
[AN124, section 1.2](https://www.silabs.com/documents/public/application-notes/AN124.pdf#page=2)
describes how the pin returns to GPIO after a C2 frame.

The [dedicated fixture](../../internal/probe/testdata/c2d_trace.c) samples
a foreground counter from a Timer 2 ISR. It uses the idle data wire
without clocking C2 or issuing debug commands. It requires instrumented
firmware, Timer 2 interrupts, the crossbar enabled and P2.7 available
as an open-drain output. Use only a dedicated 3.3 V bench with C2D
connected exclusively to the Pi and target. Follow the backup, image
audit, dry-run, verification and restore procedure below. Build with
`djnz51 -target efm8sb10f8g -html -o idle.hex internal/probe/testdata/c2d_trace.c`.

After programming, copy [c2d_trace.py](../../internal/probe/testdata/c2d_trace.py) to the Pi.
Keep SPI1 idle and stop other GPIO27 users. Capture with libgpiod v2.
Release the line before attaching the debugger, then start a new
capture after resume.

```sh
gpiomon -c 0 -b pull-up --idle-timeout 1s -n 64000 -F '%S %e' 27 > edges
python3 c2d_trace.py edges
```

The pull-up was necessary on the Pi 3B. Each frame carries a sequence
byte, its complement, a sample and its complement, least significant
bit first. Low pulses span one or three timer ticks. A long high gap
separates frames. The decoder assumes the SB1 reset clock and discards
partial frames at capture boundaries. Complement checks detect some
errors and cannot guarantee integrity.

The Pi accepted 996 of 999 complete frames with three sequence
discontinuities at a median interval of 22.35 ms. A separate capture
after halted inspection and resume accepted 49 of 49. This measures
delivery of one sampled byte per frame. The foreground loop runs during
capture and pays the cost of an interrupt every 512 system clocks.

## Reproduction

Use an exclusively reserved disposable board, with permission to program
and an agreed, tested restore image. Follow the [SPI1 setup and recovery
instructions](../hardware.md#spi1-clock-with-concurrent-serial). Keep other
SPI1 clients off the bus. These commands assume a 64-bit Linux Pi and
the default SPI1 CE2 and GPIO27 wiring.

```sh
src=internal/probe/testdata/trace.c
djnz51 -target efm8sb10f8g -html -o base.hex "$src"
djnz51 -target efm8sb10f8g -html -D RECORDER=1 -o plain.hex "$src"
djnz51 -target efm8sb10f8g -html -D RECORDER=1 -D TIMER=1 -o timer.hex "$src"
GOOS=linux GOARCH=arm64 go test -c -o check ./internal/probe
```

Audit each linked listing and map before transfer. The
[trace firmware](../../internal/probe/testdata/trace.c) disables the
watchdog, uses only internal memory and optionally Timer 2, and leaves
ports and the crossbar alone. These addresses and budgets describe the
measured images. Compare them with the [test constants](../../internal/probe/live_trace_test.go)
and your build. Addresses are hex.

| Image | DATA counter | SP initial | Stack budget (bytes) | Start / end PC |
| --- | --- | --- | ---: | --- |
| base | 31 | 39 | 6 | — |
| plain | 31 | 3a | 6 | 0048 / 010b |
| timer | 39 | 43 | 15 | 0087 / 014a |

Upper IDATA and on-chip XDATA counters are at 81 and 01 respectively.
Each counter has distinct sentinels on both sides. The counters advance
in order with offsets 00, 55 and aa. An arbitrary halt can catch a
one-step difference. The base loop's outlined calls can raise SP to 3b.

On the Pi, check identity, then dry-run, program and verify each matching
image before its tests. Only use the normal flash command for programming.

```sh
djnz51 c2 probe target -transport spi-gpio
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g -dry-run base.hex
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g base.hex
djnz51 c2 verify -transport spi-gpio -target efm8sb10f8g base.hex
DJNZ51_SB1_TRACE=baseline ./check -test.v -test.run '^TestSB1LiveTrace$'
```

The test checks device 25, revision 02 and running status. Confirm
derivative 03 separately in the dry run. The baseline halts, checks
memory and resets. Let the target boot before each live request.
Replace `baseline` with **one** of `data` (direct 31), `idata` (indirect
81), `sp` (direct 81) or `lower` (indirect 31). The live path logs
FPDAT transactions and never requests halt or resume. A timeout fails
the test and triggers a physical C2 reset. Do not blindly retry. Inspect
the failure, confirm recovery and repeat the halted baseline before
any independent trial. An unfinished command precludes a post-command
FPCTL read. Never run the XRAM inspector live because it writes SFRPAGE
and debug address registers.

For timing controls program plain.hex or timer.hex and select the
matching `plain` or `timer` mode. Each takes about two minutes. Restore
and verify the agreed firmware and check normal operation afterwards.

## Flight recorder

The single producer invalidates the slot, writes two counter bytes,
then publishes sequence 1–255, skipping zero. The host reads upper IDATA
83–9a twice while halted and checks the sequence around the payload.
The ring takes 24 bytes plus three metadata bytes (sequence, next slot
and saturating publication count). It overwrites the oldest slot without
waiting. Ten publications per measured interval force two losses per
interval. A count above eight indicates overwrite since boot. Saturation
does not give an exact lifetime loss count. The host checks the full
eight-record history at each endpoint against independent sample spacing
and the expected cursor advance. The stopped producer cannot wrap during
a copy. This protocol has not been validated for concurrent copies.

## Hardware observations

On SPI1 with device 25, revision 02, derivative 03, halted direct reads
of 30–35 gave `ff 01 00 82 ff ff`. Indirect reads of the same addresses
gave, for example, `59 c3 a6 00 01 bd`, with corresponding upper IDATA
`37 18 c8`, XDATA `1b 6d e4` and SP 39. Use indirect reads for physical
lower RAM too. The initial direct mismatch was investigated with a reset
and separate single-byte controls.

All four live trials started with status and FPCTL zero. Each selected
FPDAT (b4) and sent only the opcode (09 twice, 0b twice). Status stayed
zero for 4,457–4,559 polls over 500.56–500.74 ms. The C2 frames completed
without a wire WAIT error. The monitor never signalled output ready for
the command acknowledgement, so even the intended address and length
were never sent. Each trial ended with physical reset and a successful
halted recheck. No successful live samples, no live XRAM trial and no
safe basis for sustained memory polling or a throughput estimate. This
rules out the tested protocol on this configuration. It cannot establish
whether the processor stalled during a failed command or whether another
silicon revision or protocol could support live reads.

### Execution during a pending request

On the same SB1 revision, a Pi 3B timed 50,000 iterations of the
no-interrupt recorder between hardware breakpoints. The image built
at `3850b5e` has phase stores at 0048 and 00c4, initial SP 3b and an
eight-byte stack budget. The PCs in the reproduction table above
belong to a different build. These measurements used a temporary test
harness. Each trial included a halted inspection and a full control
interval before the measured resume. A physical reset ended each trial.

With FPCTL zero after resume, both read opcodes timed out before the
address phase. The Pi observed the endpoint via the break bit during
the acknowledgement wait. Times are milliseconds from resume.

| Opcode | Control endpoint | Request | Observed endpoint |
| --- | ---: | ---: | ---: |
| 09 direct | 3659.316 | 3363.199 | 3659.122 |
| 0b indirect | 3659.121 | 3362.640 | 3659.223 |

Status changed from 00 to 04 and stayed there until timeout. The CPU
made progress during the request. One pair per opcode cannot exclude
short stalls. A fresh indirect request issued after a breakpoint with
FPCTL still zero timed out with status 06 (break and input busy).

Setting FPCTL to one alone allowed indirect reads without sending the
halt opcode. Three reads of IDATA 81 returned the same byte. Holding
this setting for about 503 ms delayed the endpoint by 504 ms relative
to its control. The progress check passed after release. Treat this
as a halt even when the break bit is clear.

Halted XRAM checks passed. The XRAM data port also requires opcode 09
before the host can specify the register. No live debug-page writes
or concurrent XRAM reads were attempted.

### Timing controls

Each cell gives median milliseconds [minimum, maximum] over five runs.
The Pi timed 50,000 iterations from the resume request to observation
of the second hardware breakpoint using Go's monotonic clock. Conditions
rotated each round. Extra traffic occupied one second starting 200 ms
after resume. All runs polled status for the endpoint from 1.5 s onward.
The halt control requested one 50 ms sleep between halt and resume.

| Extra traffic | No ISR (ms) | Timer 2 (ms) |
| --- | ---: | ---: |
| Idle | 3658.491 [3658.335, 3658.664] | 3711.274 [3710.960, 3711.392] |
| 1 status poll | 3658.522 [3658.300, 3658.646] | 3711.236 [3711.138, 3711.418] |
| 10 status polls | 3658.447 [3658.408, 3658.514] | 3711.162 [3711.086, 3711.450] |
| 50 status polls | 3658.447 [3658.332, 3658.714] | 3711.250 [3711.118, 3711.310] |
| Continuous status | 3658.404 [3658.233, 3658.670] | 3711.149 [3711.103, 3711.291] |
| Halt once | 3710.134 [3709.942, 3710.241] | 3762.906 [3762.796, 3763.939] |

Continuous status completed 7,820–8,968 polls without interrupts and
8,206–9,002 with Timer 2. The final status transaction took 109–164 µs.
Individual transactions earlier in endpoint polling took up to 4.87 ms,
so host scheduling can limit resolution. The slowest status-only run
exceeded the fastest corresponding idle run by at most 0.50 ms across
both builds (under 0.014% of each workload). This is an empirical bound
on observed differences, not a guarantee for individual stalls or a
bound for memory reads.

All 60 windows passed progress, sentinel, sticky fault and recorder
checks, including sequence wrap. No unexpected resets or timing-control
transport failures were observed. All 30 Timer 2 windows counted 2,241
interrupts at 4,096 clocks per period. The maximum sampled ISR latency
was 23 clocks in every window and the high-byte late flag stayed clear.
The deliberate stop added about 51.6 ms to both host medians without
changing the ISR measurements. Timer checks alone can miss a frozen core.

## Buffered breakpoint experiment

The production backend uses the prefix strategy below. It stores one
length byte followed by the payload. The experimental fixture adds sequence
and limit bytes to check delivery and compare buffer sizes.

[hybrid.c](../../internal/probe/testdata/hybrid.c) uses the stdio output
hook to collect bytes in upper IDATA. A full buffer, newline (including
the newline itself), or explicit flush of a partial line reaches a single
NOP. Without a breakpoint the target discards those bytes and continues.
There is no backlog for a late attachment. With the comparator armed,
the CPU stops until the host services it. An abandoned session can leave
the target stopped. The example assumes a single producer. Serialize
whole messages if adapting it to threads.

The [hardware test](../../internal/probe/hybrid_test.go) synchronizes at
the start of a pass, then uses one comparator at the NOP throughout
capture. It polls status, latches the stop, verifies the PC, reads the
mailbox indirectly and checks the sequence, length and bytes. The tested
SB1 resumes past the NOP with the comparator still armed. This avoids
per-message disarm, step and rearm. After capture it restores the
comparator, releases the CPU and checks progress after 100 ms.

Follow the same board reservation, audit, programming and restore
procedure above. Build the dedicated image and test binary as follows.

```sh
djnz51 -target efm8sb10f8g -html -o stdio.hex internal/probe/testdata/hybrid.c
GOOS=linux GOARCH=arm64 go test -c -o hcheck ./internal/probe
```

The measured 424-byte image used sync PC 0068, trap PC 0111 and
mailbox 8e–d0. It started SP at 7f and budgeted 14 stack bytes.
Check `hybridSync`, `hybridTrap` and `hybridBox` against your listing
and map before using the test binary. The sync point must precede the
transition from a 64-byte limit to a one-byte limit. The trap must be
the NOP in `flush`. It reserves 64 payload bytes and three header bytes
(sequence, test limit, length) across all settings. On the Pi with
stdio.hex programmed, select one strategy per invocation.

```sh
DJNZ51_SB1_HYBRID=prefix ./hcheck -test.v -test.run '^TestSB1Hybrid$'
```

Each 128-byte workload mixes printf and putchar, with lines of 12, 80
and 1 bytes including newlines, then 35 bytes flushed explicitly.
The host reads either the entire configured buffer with the header
(`fixed`), the header then the exact payload (`split`), or the header
and first byte then any remaining bytes (`prefix`). The table gives
median useful bytes/s over five passes per strategy on SPI1. The final
column gives the maximum observed prefix service time from detection
to completion of validation, excluding detection latency and resume.

| Limit | Stops | Fixed | Split | Prefix | Longest prefix service |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 128 | 195 | 158 | 196 | 5.13 ms |
| 8 | 18 | 981 | 872 | 881 | 7.81 ms |
| 32 | 7 | 1,257 | 1,549 | 1,579 | 14.55 ms |
| 64 | 5 | 1,066 | 1,808 | 1,844 | 33.76 ms |

All 7,680 bytes across 2,370 stops matched, including sequence wrap.
Throughput includes target work and breakpoint servicing, with validation
in memory and no terminal rendering. The 32-byte prefix setting took
81 ms per workload versus 653 ms for individual bytes. For timing-sensitive
firmware use UART. Even a short newline can block for milliseconds here.
