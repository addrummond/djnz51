# Getting started with djnz51

You can compile and run your first program without a board. One
[executable](../README.md#installation) contains the compiler, headers,
simulator and debugger. Check that `djnz51 -h` lists `-semihosting`
and `djnz51 sim`. The examples assume the executable is on PATH. If you
built it locally, use the path to that executable in each command. In
its own directory, that's `./djnz51` on Linux or macOS and `.\djnz51.exe`
in PowerShell.

## First build

In a new directory, save this as `hello.c`.

```c
#include <stdio.h>

void main(void) {
    puts("Hello, 8051");
    for (;;) {}
}
```

```sh
djnz51 -target efm8sb10f8g -html -semihosting -o hello.hex hello.c
djnz51 sim -console hello.hex
```

Expect `Hello, 8051` on standard output. The instruction profile goes to
standard error. The final loop keeps the CPU busy until the simulator
reaches its step limit. To see more than an idle loop in the profile,
try the [prime sieve](simulator.md#try-the-debugger) with a breakpoint.

* `-target` selects a chip's memory limits, instruction timings, register
  names and interrupt vectors. Run `djnz51 -list-targets` for the choices.
* `-semihosting` gives `puts` a way to send bytes to the simulator.
  Keep `hello.hex.map` beside `hello.hex` so the simulator can find
  the output buffer and identify the target.
* `-html` creates `hello.hex.html`. Open it from disk and select
  **Simulator**, then **Run**. You'll see the same message. Click
  **Pause** and inspect the instruction at the program counter. The
  page embeds your source, including comments and paths.

## Choose a target

Compiler support, peripheral simulation and hardware access differ by
device. Use the [exact part number](../README.md#choosing-a-target)
for a real board. The family aliases below are convenient for experiments.

| Family or profile | Register header | Default simulation | Hardware guide |
| --- | --- | --- | --- |
| `efm8sb1` | [Sleepy Bee](peripherals.md#sleepy-bee) | CPU, timers, UART0 and selected analog, bus and clock functions | [SB1 programming](hardware.md#program-an-efm8sb1) |
| `efm8bb3` | [Busy Bee](peripherals.md#busy-bee-laser-bee-and-universal-bee) | CPU, timers, UART0 and oscillator readiness | [SLSTK2022A](hardware.md#slstk2022a-busy-bee-starter-kit) |
| `efm8lb1`, `efm8ub1`, `efm8ub2` | [Laser Bee and Universal Bee](peripherals.md#busy-bee-laser-bee-and-universal-bee) | CPU only | No built-in flash support |
| `classic` | None | Classic 8051 machine cycles | Timing comparisons only |

All EFM8 profiles support simulated semihosting. A [peripheral plugin](simulator.md#peripheral-plugins)
can model additional hardware. A named register in the debugger doesn't
guarantee that the corresponding peripheral runs.

## Try a project

Commands that use [benchmarks/](../benchmarks) assume a checkout of the
source tree. Run them from its root, with headers and companion files in
place. The binary archives contain the tools. Get the examples from the
same revision, identified by the archive's `VERSION` file.

* **Build your own firmware.** Start with [two source files](firmware.md#build-a-project),
  then [configure clangd](clang.md#editors-and-clang-tidy) or
  [port an existing C51 project](porting-from-c51.md).
* **Bring up a board.** Check the [registers and pages](peripherals.md),
  [pin assignments](board.md) and [UART clock](serial.md). Choose a
  [programmer and output path](hardware.md) before writing flash.
* **Fit a small chip.** Read the [memory map](listing.md#memory-map),
  check [pointer storage](compiler.md#pointer-model) and compare
  [integer](facilities.md#integer-widths) or [floating-point](floating-point.md#measured-cost)
  widths. [Measure speed](speed.md) before spending extra flash.
* **Handle events.** [Inject a timer interrupt](interrupts.md#compiler-managed-vectors)
  or [run two preemptive threads](threads.md#computing-e-and-π-on-two-threads).
* **Work on djnz51.** The [development guide](development/README.md)
  covers the compiler, device tables, simulator, tests and releases.
