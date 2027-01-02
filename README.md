🤖 *[Is this AI slop?](#-is-this-ai-slop)*

# djnz51

Djnz51 is an optimizing C compiler targeting
[8051](https://en.wikipedia.org/wiki/Intel_MCS-51) microcontrollers. It also
provides an 8051 simulator and support for flash programming and hardware
debugging over Silicon Labs' [C2
protocol](https://www.silabs.com/documents/public/application-notes/AN127.pdf).
For C2 programming and debugging, djnz51 allows the use of a $5 [Raspberry Pi
Pico 2](https://www.raspberrypi.com/products/raspberry-pi-pico-2/), a regular
Raspberry Pi, or the [official
programmer](https://www.silabs.com/development-tools/wireless/simplicity-link-debugger).

[Try the simulator in your browser](https://addrummond.github.io/djnz51/).
Click 'Simulator', then 'Run' to watch two C11 threads calculate the
digits of π and e on a simulated EFM8SB1.

Djnz51 runs on Linux, Windows and Mac and is able to squeeze idiomatic C11
code onto an 8051 microcontroller in most scenarios where it's at all
reasonable to do so. You no longer have to worry about memory space
annotations, choosing between memory models, or other idiosyncrasies of
toolchains stuck in the 1980s. While the inherent limitations of small 8051
microcontrollers remain, the overall C programming experience is quite
'normal', and rather close to that provided by AVR or ARM microcontrollers.

The compiler currently supports the Silicon Labs
[EFM8BB31F64G](https://www.silabs.com/documents/public/data-sheets/efm8bb3-datasheet.pdf),
[EFM8SB1](https://www.silabs.com/documents/public/data-sheets/efm8sb1-datasheet.pdf),
[EFM8LB1](https://www.silabs.com/documents/public/data-sheets/efm8lb1-datasheet.pdf),
[EFM8UB1](https://www.silabs.com/documents/public/data-sheets/efm8ub1-datasheet.pdf) and
[EFM8UB2](https://www.silabs.com/documents/public/data-sheets/efm8ub2-datasheet.pdf).
The EFM8BB31F64G and EFM8SB1 have been tested on
real hardware. Both have built-in C2 programming support and come with
[simulator models for selected peripherals](docs/README.md#simulator-and-hardware-support).
For the other targets the simulator models the CPU only by default.

To try it without hardware, see [Installation](#installation) and the
[Quick start](#quick-start).

### Features

#### Whole-program optimization

- Djnz51 chooses calling conventions across the whole program and shares
  common instruction sequences between functions (even across modules).
- Escape and lifetime analysis guide automatic allocation across DATA, IDATA,
  XDATA, BIT and CODE. The compiler can often [store a pointer in a single
  byte](docs/compiler.md#pointer-model).
- Partial evaluation lets you write general-purpose libraries in ordinary C
  and have the compiler specialize them at compile time.
  - This makes a straightforward implementation of `stdio` practical even on
    tiny targets. For `printf("x=%c", ch)`, the compiler can work out how to
    handle the format string at compile time without any special knowledge
    of `printf`.
  - The same technique enables low-overhead peripheral configuration
    libraries. In the [GPIO example](docs/configuration.md), three library
    calls compile down to two register updates.
- Djnz51 optimizes for size by default. You can [spend spare flash on
  speed](docs/speed.md) by marking individual functions, loops or blocks
  with `[[djnz51::hot]]`.
- Static stack usage analysis takes nested interrupts into account.

#### Modern C on an 8051

- [C11 with selected C23 features](docs/compatibility.md), including `#embed`
  and attribute syntax for compiler-specific annotations.
- Preemptive [C11 threads](docs/threads.md) and [atomics](docs/interrupts.md#atomics).
- [Recursion](docs/compiler.md#recursion) with automatic depth limits and
  tail call optimization for both direct and mutual recursion.
- 24-bit integers (`int24_t` and `uint24_t` in `<stdint.h>`) and [24-, 32- and 48-bit
  floating point](docs/floating-point.md).

#### Programming firmware

- Built-in [peripheral headers](docs/peripherals.md) for each supported device.
- [Interrupt handlers](docs/interrupts.md) with priority levels, nesting
  and automatic register bank selection.
- [Inline assembly](docs/inline-assembly.md) with constraint-based register selection.

#### Building and inspecting code

- A single command takes C source files and emits Intel HEX directly. You
  don't need a vendor SDK, external assembler or linker.
- Build cache speeds up rebuilds.
- Interactive HTML [source and assembly listings](docs/listing.md) with a memory map.

#### Simulation and hardware debugging

- The HTML listing includes an [8051 simulator and debugger](docs/simulator.md).
  Open the file offline in a browser to set breakpoints, step through the
  firmware, inspect memory and see semihosted output.
- The command-line simulator profiles instruction counts and target-specific
  cycle counts.
- The simulator supports [WebAssembly peripheral plugins](docs/simulator.md#peripheral-plugins)
  in both the browser and on the command line. The bundled EFM8SB1 and
  EFM8BB31F64G plugins include UART0 and timers.
- [C2 flash programming and experimental hardware debugging](docs/hardware.md)
  for the EFM8SB1 using a Silicon Labs SI-DBG1015A, a Raspberry Pi Pico 2
  or a Raspberry Pi (no kernel module required, tested on the Pi Zero and 3B).
- [Flash and debug the EFM8BB31F64G](docs/hardware.md#slstk2022a-busy-bee-starter-kit)
  and capture UART output through the starter kit’s onboard J-Link.
- [Semihosting](docs/hardware.md#semihosted-stdout) lets you print debug
  messages over C2 without using a UART pin.

### Limitations

- Compile times can be fairly long due to extensive global optimization
  passes. Djnz51 is best suited to small codebases targeting microcontrollers
  with ≤16 KB internal ROM.
- No debug or unoptimized builds. (I generally find them too big to be
  useful.) I've prioritised good assembly listing and debug tooling instead.
- Compiler error reporting is rudimentary compared to GCC or Clang.
- Bugs. Almost all optimizing compilers have bugs, and djnz51 is sure to be no
  exception. Though it's been subjected to a reasonable amount of
  testing, it is bound to contain some significant bugs unless or until
  it's more widely used.

## 🤖 Is this AI slop?

Yes and no. There's no way I could have implemented a compiler this complex by
hand. However, compilers are also good targets for automated and randomized
testing. The testing done so far on djnz51 has been rigorous enough to uncover
bugs in established compilers. In my own projects, I've found it quite
reliable.

Here's a summary of the testing so far.

#### Compiler and standard library

- Compared results for randomly generated C programs with Clang and SDCC,
  and for open source C algorithms with Clang.
- Compared preprocessor output with Clang on randomly generated inputs.
  Fuzzed the parser, error recovery and constant expression evaluator.
- Checked C11 diagnostics for valid and invalid programs and exercised the
  freestanding minimum translation limits together in a single program.
- Ran tests from [c-testsuite](https://github.com/c-testsuite/c-testsuite)
  and applicable portions of the Clang test suite. Also tried some dark
  corners of C, including Duff's device and complex function pointer types.
- Adapted examples from other compilers' bug reports. It was rare to find
  exactly the same bug, but riffing on those examples turned up plenty of
  bugs in djnz51.
- Deliberately introduced six bugs into the compiler and checked that the
  tests caught each one. These included errors in carry propagation,
  register restoration, alias analysis and constant evaluation.
- Varied memory layout, register allocation and the order of source files
  on the command line. Checked the resulting programs against an independent
  model written in Go.
- Checked that incremental builds produced the same firmware as clean
  builds after editing and reverting changes to shared headers.
- Checked floating-point arithmetic against reference calculations using
  random inputs and edge cases such as subnormal numbers, infinities and NaNs.
- Checked selected instruction sequence optimizations exhaustively over all
  possible inputs. Compared code size with SDCC on random programs
  to find missed optimizations.
- Built open source firmware targeting the EFM8 series.

#### Simulator, debugger and hardware

- Compared all 255 documented 8051 instruction encodings with SDCC's s51
  simulator, checking timing, registers and memory. Ran automated browser
  tests of the interactive debugger.
- Injected interrupts at every instruction boundary of selected routines
  in the simulator to check register preservation and atomic operations.
- Ran C11 thread tests in the simulator and on Linux with glibc. Stress
  tested preemption on real EFM8 hardware with nested interrupts, stack
  integrity checks and concurrent floating-point calculations.
- Exercised the Raspberry Pi and Pico 2 programmers and debuggers on real
  EFM8 hardware with millions of C2 transactions, thousands of single
  steps, semihosted output and recovery from interrupted debug sessions.
- Tested flash programming, live debugging and semihosting on Windows,
  Linux and macOS with both the Silicon Labs SI-DBG1015A and a Raspberry
  Pi Pico 2 running the probe firmware.

[CI](.github/workflows/ci.yml) runs many of these checks automatically,
including the s51 comparisons, floating-point stress tests and fuzzing.
The [testing guide](docs/development/testing.md) explains how to reproduce
them and where the comparisons have limitations.

## Installation

Download the archive for your system from [GitHub Releases](https://github.com/addrummond/djnz51/releases)
and extract it. Add the directory containing `djnz51` or `djnz51.exe` to your PATH.
The table gives the archive name suffixes.

| System | x86-64 | ARM64 |
| --- | --- | --- |
| Windows | `windows-amd64.zip` | `windows-arm64.zip` |
| Linux | `linux-amd64.tar.gz` | `linux-arm64.tar.gz` |
| macOS | — | `darwin-arm64.tar.gz` |

The optional `djnz51-<version>-plugins.zip` contains standalone
[WASM peripheral plugins](docs/simulator.md#peripheral-plugins).
The SB1 and BB3 models are already built into djnz51.

If you use [mise](https://mise.jdx.dev/), you can install the binary with its ubi backend:

```sh
mise use -g 'ubi:addrummond/djnz51[exe=djnz51]@latest'
```

To build from source, run this from the repository root with Go 1.26.11
or newer:

```sh
go build -trimpath -o djnz51 ./cmd/djnz51
```

On Windows, use `-o djnz51.exe`.

## Quick start

Find the 25 primes below 100 without any hardware. This
[trial division example](benchmarks/trial_division.c) checks each number
without storing an array in RAM. It stops testing divisors once their
square exceeds the number because any larger factor has a smaller partner.

```c
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

static bool is_prime(uint8_t n) {
    for (uint8_t d = 2; d * d <= n; ++d) {
        if (n % d == 0)
            return false;
    }
    return n >= 2;
}

void main(void) {
    for (uint8_t n = 2; n < 100; ++n) {
        if (is_prime(n))
            printf("%d\n", n);
    }

    __halt();
}
```

Save this as `primes.c` and run

```sh
djnz51 -target efm8sb10f8g -semihosting -html -o primes.hex primes.c
```

From the repository root, use `benchmarks/trial_division.c` in place of `primes.c`.

Open `primes.hex.html` in a browser, select **Simulator** and click **Run**.
The console opens automatically and prints one prime per line, from 2 to
97. The simulator pauses at `__halt()` and shows **Program finished**.

You can also run the same firmware in a terminal.

```sh
djnz51 sim -console primes.hex
```

Keep the matching `.map` file beside the HEX file for automatic stopping.
The [simulator console](docs/simulator.md#firmware-console) reads
`printf` output directly from the firmware's semihosting buffer, so
you don't need to configure a UART.

Alongside the HTML listing you'll find the firmware (`primes.hex`), a JSON
memory map (`primes.hex.map`) and a text listing (`primes.hex.lst`).

For a more complex demo, try [digits.c](benchmarks/threads/digits.c). Two
threads calculate *e* and π. Each prints one more decimal place per line
and stops after twelve places. A condition variable keeps the two threads
within two places of each other. Output goes over UART0 or, with
`-semihosting`, over C2. Timer 2 can switch threads even in the middle of a
floating-point division. The whole program fits in the 8 KB of flash of
an EFM8SB10F8G. See the [build instructions and sample
output](docs/threads.md#computing-e-and-π-on-two-threads).

## Building firmware

Pass all C files together, with options before the first filename. Here's
an example with headers in `include/` and source files in `src/`:

```sh
djnz51 -target efm8sb10f8g -I include -D BOARD_REV=2 -html -o app.hex src/*.c
```

djnz51 compiles the whole program in one go. There's no separate compilation.
The [build cache](docs/firmware.md#build-cache) speeds up rebuilds automatically,
so keep passing every source file even when you've only changed one.

Run `djnz51 -h` for compiler options, `djnz51 sim -h` for simulation and
profiling, or `djnz51 bench -h` for self-tests and benchmarks.

The [two-file example](docs/firmware.md#build-a-project) shows how to
build a project with a shared header.

## Supported targets and memory limits

Run `djnz51 -list-targets` to see supported parts, memory sizes, priority
levels and interrupt vectors. Use the same `-target` when compiling and
profiling with `djnz51 sim`. See [simulator and hardware support](docs/README.md#simulator-and-hardware-support)
for the peripherals and programming tools available for each family.

| Target | Usable flash (bytes) | Internal RAM (bytes) | Physical XDATA (bytes) |
| --- | ---: | ---: | ---: |
| `efm8sb10f8g`, `efm8sb10f8a` | 8191 | 256 | 256 |
| `efm8sb10f4g` | 4095 | 256 | 256 |
| `efm8sb10f2g` | 2047 | 256 | 0 |
| `efm8bb31f64g`, `efm8lb12f64e` | 64000 | 256 | 4096 |
| `efm8lb12f32e`, `efm8lb11f32e` | 32768 | 256 | 2048 |
| `efm8lb11f16e`, `efm8lb10f16e` | 16384 | 256 | 1024 |
| `efm8ub10f16g`, `efm8ub11f16g` | 16384 | 256 | 2048 |
| `efm8ub10f8g` | 8192 | 256 | 2048 |
| `efm8ub20f32g` | 32767 | 256 | 2048 |

Target names are case insensitive. The family aliases `efm8bb3`, `efm8sb1`, `efm8lb1`,
`efm8ub1` and `efm8ub2` select `efm8bb31f64g`, `efm8sb10f8g`, `efm8lb12f64e`, `efm8ub10f16g`
and `efm8ub20f32g` respectively. Use `classic` for timing comparisons with
a classic 8051. Check the [memory map](docs/listing.md#memory-map) for the
XDATA available to your program.

## Writing firmware

Include `<device.h>` to get the [register definitions](docs/peripherals.md)
for your target. The firmware guide shows how to
[configure a pin](docs/firmware.md#peripheral-registers),
[send console output](docs/firmware.md#choose-a-console)
and [measure flash usage](docs/firmware.md#measuring-flash-usage).

If you're used to writing C for a larger machine, note that `int` is 16 bits
and `double` is 48 bits. See [data layout](docs/firmware.md#data-layout) for
the other types and [the C compatibility guide](docs/compatibility.md) for
language and library support.

You can also try [triggering a timer interrupt](docs/interrupts.md#compiler-managed-vectors)
in the debugger or [measuring the speedup](docs/speed.md#speed-selection)
from spending seven extra bytes of flash on a shift.

## Porting firmware from Keil C51

Point your favorite agent at [Porting from C51](docs/porting-from-c51.md) for
instructions, including register and bit declarations, SDK headers and
assembly replacements.

In most cases you can simply remove `data`, `idata`, `xdata` etc. from
declarations and let djnz51 [choose where to store
objects](docs/compiler.md#placement). Watch out for differences in signedness
and precision. C51's plain `char` is signed and its `double` is the same as
its 32-bit `float`. Use `1.0f` instead of `1.0` to keep [floating-point
arithmetic](docs/floating-point.md) in single precision, or include
`<float24.h>` and use `(float24_t)1.0` to take advantage of djnz51's support for
compact 24-bit floats.

## Documentation

⚠️ *I'm still working through the docs linked here to make them more
human-friendly.*

| Task | Guides |
| --- | --- |
| Start or port a project | [Getting started](docs/README.md) · [Writing firmware](docs/firmware.md) · [Porting from C51](docs/porting-from-c51.md) |
| Check language and library support | [C dialect and headers](docs/compatibility.md) · [Pointers and calls](docs/compiler.md) · [Integer arithmetic and variadic functions](docs/facilities.md) · [Floating point](docs/floating-point.md) · [Assertions](docs/firmware.md#runtime-assertions) |
| Configure peripherals | [Registers](docs/peripherals.md) · [Board pinout](docs/board.md) · [Compile-time configuration](docs/configuration.md) · [GPIO](docs/gpio.md) · [Timer 1 and UART0](docs/serial.md) |
| Manage concurrent code | [Threads](docs/threads.md) · [Interrupts and stack bounds](docs/interrupts.md) · [Atomics](docs/interrupts.md#atomics) |
| Inspect and optimize a build | [Listings and memory maps](docs/listing.md) · [Profiling](docs/simulator.md#command-line-profiling) · [Speed optimization](docs/speed.md) · [Inline assembly](docs/inline-assembly.md) |
| Run and debug firmware | [Simulator](docs/simulator.md) · [C2 programming, debugging and console output](docs/hardware.md) |
| Work on the compiler | [Development guide](docs/development/README.md) · [Testing](docs/development/testing.md) · [Release checklist](docs/development/release.md) |

## License

[MIT](LICENSE) © 2026 Alex Drummond.

The [MAX7219 firmware fixture](benchmarks/max7219/) includes
[MIT-licensed upstream code](benchmarks/max7219/upstream/LICENSE) © 2024 Vishal Shrivastava.
