# djnz51

> **Archived draft.** For current downloads, supported targets and usage,
> see the [project README](README.md) and [firmware guides](docs/README.md).

djnz51 is an experimental whole-program C compiler for the 8051, written in Go.
It takes all your C files in one invocation, chooses memory regions and
calling conventions across the program, and emits Intel HEX directly.
The compiler targets EFM8SB1, EFM8LB1, EFM8UB1 and EFM8UB2 devices. Check the
[language limits](docs/compatibility.md) before porting firmware.
Validate code on your hardware before deployment.

## Binary downloads

Download a tarball from [GitHub Releases](https://github.com/addrummond/djnz51/releases).
Choose `linux-amd64` for Linux x86-64, `linux-arm64` for 64-bit ARM Linux
or `darwin-arm64` for Apple silicon Macs. The macOS binaries are not
Developer ID signed or notarized.

The compiler, simulator and benchmarks share one executable, `djnz51`.
Download `SHA256SUMS` alongside the archive. From the download directory,
replace `ARCHIVE` with the archive filename in this example.

```sh
archive=ARCHIVE
grep -F "  ./$archive" SHA256SUMS | shasum -a 256 -c -
tar -xzf "$archive"
cd "${archive%.tar.gz}"
djnz51 -h
```

On Linux you can use `sha256sum -c -` in place of `shasum -a 256 -c -`.
Copy `djnz51` to a directory on PATH. It runs without Go.
Run `djnz51 sim -h` for simulation and profiling options or `djnz51 bench -h`
for self-tests and benchmarks. Version 0.1.0 ships the simulator separately
as `sim51`.
For Simplicity Link adapters, see [programming and serial output](docs/hardware.md).

## Quick start from source

Go 1.26.11 or newer is the only dependency for building djnz51 and running
the default tests. If you use mise, `mise install` installs the pinned Go
version and the tools for [rebuilding the embedded simulator](docs/development/testing.md#rebuilding-the-offline-simulator).
From the repository root, build the Pixels benchmark.

```sh
go test ./...
go build -trimpath -o djnz51 ./cmd/djnz51
export PATH="$PWD:$PATH"
djnz51 -target efm8sb10f8g -html -o pixels.hex benchmarks/pixels/main.c benchmarks/pixels/pixels.c
```

Open `pixels.hex.html` to explore the source and assembly. Select
**Simulator** to [step through the image](docs/simulator.md) in the browser.
The compiler also writes a JSON map (`pixels.hex.map`) and a text listing
(`pixels.hex.lst`). Use a dedicated output path. A rebuild invalidates the
previous image and requested sidecars before compilation.

Run `djnz51 -h` for options or `go install ./cmd/djnz51` to install the compiler.

The compiler includes standard and peripheral headers and emits machine
code directly. You can build firmware without a vendor SDK, external
assembler or Keil installation.

For a hardware example, try [computing e and π on two threads](docs/threads.md#computing-e-and-π-on-two-threads).
The EFM8SB1 runs both calculations preemptively and prints the results
over one serial port, one complete line at a time.

## Working with firmware

Pass all translation units together. Put options such as `-I` and `-D`
before the first source file. For example, from a project directory:

```sh
djnz51 -target efm8sb10f8g -I include -D BOARD_REV=2 -html -o app.hex src/*.c
```

The compiler optimizes for size across all files. Leave RAM placement
automatic unless hardware requires a particular region. Use the
[listing and memory map](docs/listing.md) to check what fits, then
[profile](docs/simulator.md#command-line-profiling) timing-sensitive code
before marking functions `[[djnz51::hot]]`.

## Choosing a target

Compilation and simulation require `-target`. Run either command with
`-list-targets` to see supported parts, usable memory, priority counts and interrupt vectors.
Use the same target for compiling and profiling. HEX files carry no device
identity. The JSON map and offline HTML debugger include the selected target.

| Target | Usable flash (bytes) | Internal RAM | XDATA |
| --- | ---: | ---: | ---: |
| `efm8sb10f8g`, `efm8sb10f8a` | 8191 | 256 | 256 |
| `efm8sb10f4g` | 4095 | 256 | 256 |
| `efm8sb10f2g` | 2047 | 256 | 0 |
| `efm8lb12f64e` | 64000 | 256 | 4096 |
| `efm8lb12f32e`, `efm8lb11f32e` | 32768 | 256 | 2048 |
| `efm8lb11f16e`, `efm8lb10f16e` | 16384 | 256 | 1024 |
| `efm8ub10f16g`, `efm8ub11f16g` | 16384 | 256 | 2048 |
| `efm8ub10f8g` | 8192 | 256 | 2048 |
| `efm8ub20f32g` | 32767 | 256 | 2048 |

Names are case insensitive. The aliases `efm8sb1`, `efm8lb1`, `efm8ub1` and `efm8ub2`
select `efm8sb10f8g`, `efm8lb12f64e`, `efm8ub10f16g` and `efm8ub20f32g` respectively.
The compiler defines `__CIP51__`, the family macro (such as `__EFM8LB1__`)
and the part macro (such as `__EFM8LB12F64E__`) as 1.

**XDATA** shows physical capacity. The compiler can use all general-purpose
XDATA. On UB1 the upper 1024 bytes belong to the USB FIFO. Keep
`EMI0CN` at zero when accessing compiler-managed objects. Flash limits
exclude the SB1 and UB2 lock bytes and the LB1 security page. Allow separately
for any bootloader you retain.

See the [SB1](https://www.silabs.com/documents/public/data-sheets/efm8sb1-datasheet.pdf),
[LB1](https://www.silabs.com/documents/public/data-sheets/efm8lb1-datasheet.pdf)
[UB1](https://www.silabs.com/documents/public/data-sheets/efm8ub1-datasheet.pdf)
and [UB2](https://www.silabs.com/documents/public/data-sheets/efm8ub2-datasheet.pdf)
data sheets for part details. For timing comparisons, `classic` uses classic 8051 machine
cycles, vectors 0–4 and the same memory limits as the 8 KB profile.

## Documentation

| Task | Guides |
| --- | --- |
| Start a project | [Writing firmware](docs/firmware.md) · [Porting from C51](docs/porting-from-c51.md) · [Clang and editor setup](docs/clang.md) |
| Check language support | [C dialect and headers](docs/compatibility.md) · [Data layout, pointers and calls](docs/compiler.md) · [Integer costs and variadic functions](docs/facilities.md) · [Floating point](docs/floating-point.md) |
| Configure hardware | [Peripheral registers](docs/peripherals.md) · [Compile-time configuration](docs/configuration.md) · [GPIO](docs/gpio.md) · [Timer 1 and UART0](docs/serial.md) |
| Work close to the CPU | [Interrupts, atomics and stack bounds](docs/interrupts.md) · [Inline assembly](docs/inline-assembly.md) |
| Inspect and tune a build | [Interactive listings](docs/listing.md) · [Simulator and debugger](docs/simulator.md) · [Speed optimization](docs/speed.md) · [Build cache](docs/firmware.md#build-cache) |

For work on the compiler itself, see the [development guide](docs/development/README.md).

## License

[MIT](LICENSE) © 2026 Alex Drummond.
