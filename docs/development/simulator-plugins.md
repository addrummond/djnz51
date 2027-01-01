# WASM peripheral plugins

Use a plugin to supply register behavior, timed events, interrupts and
console channels for an existing [target profile](../../README.md#supported-targets-and-memory-limits).
If you only need to run a prebuilt module, see [selecting a plugin](../simulator.md#peripheral-plugins).
For callbacks inside a Go application, see [the embedding API](../simulator.md#embedding-the-simulator-in-go).

The CPU imports functions from a module named `peripheral`. The CLI registers
the selected module with wazero. The offline page passes the module's exports
directly to the CPU's WebAssembly imports. Each instance has its own memory.
The CPU calls the peripheral without a trip through the host on each step.

The [release plugin ZIP](../simulator.md#peripheral-plugins) contains
`sb1.wasm`, `bb3.wasm` and the `mailbox.wasm` example. For normal Go builds
and tests, the repository already contains the binaries. To change the
models, [rebuild them](testing.md#rebuilding-the-offline-simulator) with
the pinned TinyGo toolchain.
A replacement can use any language that exports the signatures below.
The [reference plugins](../../internal/peripheral/guest/main.go) share
[device models](../../internal/peripheral/model) with the Go embedding API.

## Implementing another device

Start from the [standalone mailbox example](../../internal/peripheral/testdata/mailbox/main.go).
It imports no djnz51 packages. It uses address 0x9E to select one of 256
banks, raises nested interrupts on vectors 41 and 42 and provides two
console channels. The same [test image](../../internal/peripheral/testdata/program.go)
runs on the prebuilt CPU in wazero and Chromium. Run the example from
the repository root using the checked-in modules.

```sh
mise exec -- go test -count=1 -run TestMailboxPlugin ./cmd/djnz51
DJNZ51_CHROME=google-chrome mise exec -- go test -count=1 -run TestOfflineMailbox ./internal/listing
```

The [CLI test](../../cmd/djnz51/sim_test.go) sends `X` to the `mail`
channel and runs 20 steps. It expects `AXHL` on `trace`, `)*!!` on
`mail` and `AX)*H!L!` in execution order. The `H` before `L` checks
interrupt priority. A successful test prints the usual Go test result.
Set `DJNZ51_CHROME` to an installed executable for the browser test.

To rebuild just the example plugin with the
[pinned tools](testing.md#rebuilding-the-offline-simulator), run

```sh
mise exec -- tinygo build -target=wasm-unknown -gc=leaking -no-debug -panic=trap -opt=2 \
  -o internal/peripheral/testdata/mailbox.wasm ./internal/peripheral/testdata/mailbox
```

The example uses fixed storage. Use a collecting allocator if your plugin
allocates during execution or reset. Select a compatible CPU profile for
the firmware. It determines instruction timing, opcode support and memory
limits. Compiler vector checks, C headers and debugger register names
come from that profile. A plugin cannot add compiler targets.

## Interface

All functions in the table are required. Arguments and results are WASM
`i32` except the two clock counts, which are `i64`. Addresses are absolute
SFR addresses from 0x80 through 0xFF. Register values use the low byte.

| Export | Behaviour |
| --- | --- |
| `reset()` | Initialize all owned registers, page state, pending events and input queues. |
| `owns(address) -> bool` | Claim this address across all banks. The device resolves aliases and tracks its own selector. |
| `peek(address) -> value` | Inspect the selected bank without side effects. |
| `poke(address, value)` | Edit the selected bank without triggering firmware write effects. |
| `read(address) -> value` | Perform a firmware read, including latch or clear effects. |
| `write(address, value) -> bool` | Apply a firmware write. Return nonzero to defer interrupts for one instruction. |
| `xpage() -> byte` | Supply the upper address byte for MOVX @Ri without side effects. Return zero for an unpaged 256-byte window. |
| `pending(ie, ip) -> request` | Report the highest-priority enabled request without consuming it. |
| `ack(vector)` | Accept an interrupt. Clear flags and save or switch banks as appropriate. |
| `reti()` | Complete the innermost accepted interrupt and restore device state. |
| `advance(now) -> deadline` | Advance to the absolute simulated clock count. Return zero while running or an absolute next event time while asleep. |
| `channel(id, index) -> byte` | Return a byte of the channel name, or its input capability at index 32. |
| `input(id, value)` | Queue one incoming byte for a channel. |

The optional import `host.output(id, value)` takes two `i32` arguments and
returns nothing. The host calls an optional `_initialize()` once when
instantiating the plugin. There is no WASI dependency.

The CPU calls `reset` and queries ownership once per reset. It retains SP,
DPL, DPH, IE, IP, PSW, ACC and B. SP starts at 7. Unclaimed SFRs have
flat, zero-initialized storage. To implement a paged register, claim
both its address and its selector. Apply the same bank selection to
debugger and firmware accesses. Plugins replace the entire peripheral
model, including any classic interrupt sources.

The CPU polls with EA set at eligible instruction boundaries. Return zero
for no request or `0x10000 | (priority << 8) | vector` with both fields in
0–255. Larger priorities preempt smaller ones. The device resolves ties.
The CPU calls `ack` only when accepting the request, then enters
`3 + 8 * vector`. Writes to IE and IP and execution of RETI defer polling
for one instruction. The CPU calls `advance` after instructions, interrupt
entries and sleeping events. An expired deadline or an all-ones clock
count while asleep stops execution with an error.

Channel IDs run from 0 through 255, skipping 1 for semihosting. Enumerate
consecutively. An empty name ends the list. Indices 0–31 return up to
32 ASCII characters, padded with zero. Names must be unique, using
lowercase letters, digits, underscores and hyphens. The names `all` and
`semihosting` are reserved. At index 32 return nonzero if input is
supported. Keep this metadata stable across resets. Emit output only
on declared channels during execution. A device without a console can
return zero for all queries and ignore input.

## Testing and performance

Run `go test ./internal/peripheral ./sim ./cmd/djnz51` to exercise both
bundled modules, the embedding API and an explicit override. The timer
test compares the linked WASM machines with the directly compiled Go
models. [Browser checks](testing.md#rebuilding-the-offline-simulator)
also exercise a target with a supplied plugin and no built-in one.

```sh
mise exec -- go test ./internal/peripheral -run '^$' -bench LinkedRun -count 5
```

Each benchmark includes startup, five million steps and profile transfer.
Compare wall time separately from simulated clocks. For a firmware
comparison, use the same HEX and map with each executable. Compare stdout
and the JSON profile on stderr, including successor counts and interrupts.

```sh
djnz51 -target efm8sb10f8g -max-threads 2 -o digits.hex benchmarks/threads/digits.c
djnz51 sim -console -json -steps 10000000 digits.hex >digits.out 2>digits.json
python3 benchmarks/threads/check_digits.py <digits.out
```

The CPU allocates its profile for the lifetime of a run. The CLI releases
the instance on exit. Browser reset creates a fresh CPU from the compiled
module and restores breakpoints. Peripheral modules have separate heaps
and must support repeated resets.
