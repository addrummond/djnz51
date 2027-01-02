# Compiler development

For firmware projects, start with the [user guides](../README.md).
To work on the compiler, run these commands from the repository root.
The ordinary build uses Go and the checked-in WebAssembly assets.
Use [the pinned versions](../../.tool-versions) with mise for regeneration.

```sh
mise install
mise exec -- go build -trimpath -o djnz51 ./cmd/djnz51
export PATH="$PWD:$PATH"
djnz51 bench smoke
mise exec -- go test ./...
mise exec -- go vet ./...
```

## Find the implementation

| Task | Start here |
| --- | --- |
| Add syntax or change diagnostics | [Frontend phases](frontend.md#phase-contracts), [C11 audit](c11.md), [generated cases](testing.md#generated-c11-checks) |
| Work on editor support | [Language server and real editor tests](lsp.md) |
| Investigate large images or slow builds | [Optimizer](optimizer.md), [build cache](optimizer.md#build-cache), [resource measurements](testing.md#compiler-resource-measurements) |
| Change scheduler code | [Scheduler invariants and timing probes](threads.md), [thread API](../threads.md) |
| Add device data or configuration helpers | [Peripheral data](#peripheral-data), [board planning](peripheral-config.md) |
| Change the simulator | [WASM plugin interface](simulator-plugins.md), [regenerate and test](testing.md#rebuilding-the-offline-simulator) |
| Reproduce a compiler bug | [Testing guide](testing.md), [historical probes](historical-bugs.md), [differential campaigns](testing.md#structured-differential-campaigns) |
| Test a physical programmer | [Pico 2](pico.md), [Pi SPI1](pi-spi.md), [C2 trace experiments](c2-trace.md) |
| Check distribution artifacts | [CI and release checklist](release.md) |

## Benchmarking code size

Use the [portable workloads](../../internal/bench/workload.go) to compare
linked images. For example, run
`djnz51 -target classic -measure-only benchmarks/sampling.c`.
The optional [local comparison](testing.md#compare-with-keil) with
`bench release` allows at most 5% over a separately licensed reference
on **each** workload. Publishing a GitHub release runs the [CI jobs](release.md#continuous-integration)
independently of this local check. Count programmed bytes including startup and tables.
Check the simulated output before comparing sizes. These tests cannot
establish timing or peripheral behavior on a board.

| Workload | djnz51 bytes | djnz51 RAM including stack |
| --- | ---: | ---: |
| [Debounce](../../benchmarks/debounce.c) | 64 | 15 |
| [Pixels](../../benchmarks/pixels) | 136 | 14 |
| [Sampling](../../benchmarks/sampling.c) | 322 | 27 |
| [Formatting](../../benchmarks/format) | 260 | 47 |
| [Combined](../../benchmarks/combined/main.c) | 417 | 127 |

These are sample measurements for the normal `classic` layout. Rerun the benchmarks for a specific revision.

## Peripheral data

[The BB3/LB1, UB1 and UB2 tables](../../internal/device/paged.go) describe page aliases,
direct registers and vectors. [The BB3 tables](../../internal/device/efm8bb3.go)
add reset values, field encodings, access modes and word bindings to the
shared address map. [The SB1 tables](../../internal/device/efm8sb1.go) contain hardware facts
derived independently from the register index in chapter 3, interrupt table
in chapter 6 and individual peripheral chapters. They contain no vendor header
code. Field values are unshifted in Go. The generator shifts them for C.
The reset mask marks bits with a specified reset value.

After editing the tables, run `mise exec -- go generate ./internal/device`,
then [rebuild the simulator](testing.md#rebuilding-the-offline-simulator).
Commit the generated header, plugin register layouts, peripheral modules
and debugger together with the data. CI checks the generated files.
