# 8051 simulator

The Go CPU runs djnz51 compiler tests, the command-line profiler and the
offline HTML debugger. It accepts machine code, so an image can come from
djnz51 or another 8051 compiler.

* With a binary download, [run a small first program](README.md#first-build).
  With the source tree, [step through the sieve](#try-the-debugger).
* With a HEX file, [profile the CPU](#command-line-profiling) or
  [read console output](#firmware-console). Semihosting also needs the map.
* For board-specific behavior, check the [peripheral models](#peripheral-plugins)
  or [embed the simulator in Go](#embedding-the-simulator-in-go).
* For a physical chip, see [the C2 debugger](hardware.md#hardware-debugger-in-the-browser).

## Try the debugger

From the repository root, build the [Sieve of Eratosthenes](../benchmarks/primes.c).
It finds the 25 primes below 100 and prints each one with `printf`.
The commands assume [djnz51 is on PATH](../README.md#installation).

```sh
djnz51 -target efm8sb10f8g -semihosting -html -o primes.hex benchmarks/primes.c
```

Open `primes.hex.html` in a recent browser with JavaScript, WebAssembly
and gzip `DecompressionStream` support. The page contains the CPU,
firmware and selected peripheral plugin. It works directly from disk.

1. Select **Simulator**. The program counter starts at the reset vector.
   **Step** executes one instruction or interrupt entry.
2. Click **Run**. The simulator pauses at `__halt()` and displays
   **Program finished** when the sieve is complete.
3. The console opens on the first flush. Check that it prints 25 lines,
   starting with 2, 3, 5, 7 and 11 and ending with 83, 89 and 97.
4. Click **Console** to return to memory inspection. Choose `composite`
   under **Go to symbol**. Counting from the highlighted byte at index
   zero, the first marked numbers are 4, 6, 8 and 9. Their bytes are
   `01`. The primes are still `00`.
5. Open **Profile**. Click an address to inspect a hot instruction. The
   successor column shows the number of transfers to each observed next PC.

Click an address or line number to set a breakpoint. Click again to remove it. A function
definition covers its linked entries. A statement covers every instruction
attributed to that line, so consecutive stops can belong to one expression.
Shared instructions may be reached from several places. Select a single
assembly address for finer control. **Toggle breakpoint** acts on the
selected instruction. **Run** resumes from a stop and changes to **Pause**.
Click the **PC** value in the register display to return to the paused
instruction and its mapped source line without stepping.

IRAM contains all 256 internal bytes. Direct addresses `80`–`FF` refer to
SFRs, separate from the same addresses in upper IRAM. XDATA and CODE
use the selected device limits. XDATA is hidden on parts without it.
CODE is read-only and gaps display as dots. Selecting a bit symbol
shows its backing byte. **Write** replaces the whole byte.
Overlaid frame slots are meaningful only during their live ranges.

On EFM8 targets, **Go to symbol** includes all direct device registers.
Selecting a register leaves the simulated program's page unchanged.
To inspect another page, write the page to SFRPAGE (`BF` on UB2, `A7`
elsewhere), then select the register. This changes the page the program
sees. Use `00` or `0F` on SB1 and UB2, `00`, `10` or `20` on UB1, and
those same pages plus `30` on BB3 and LB1. Selecting a device register
on an inactive page disables **Write** and shows which page to select.
The field display includes access modes and a known-bit mask for variable
reset values where available. Debugger writes can inject status bits
even on read-only registers.

BB3, LB1, UB1 and UB2 model reset values for SP and port latches.
BB3, LB1 and UB1 also initialize SFRPGCN. Other registers on those
families start at zero.

**Reset** clears RAM and counters, resets the peripheral plugin and
preserves breakpoints. The default models use zero for variable reset
bits. Without a plugin, the classic profile sets SP to 7 and port
latches to FF. Closing the panel pauses
execution and retains the session until the page is reloaded.

## Program completion

Call `__halt();` to end a simulation at a specific point. This built-in
takes no arguments, returns no value and never returns to its caller.
On the chip it executes a two-byte jump to itself (`SJMP $`, bytes
`80 FE`). It leaves interrupts, peripherals and the watchdog alone.
Use `fflush(stdout)` first if semihosted output has a partial line.

The simulator stops before that jump, so the idle loop contributes no
cycles to the profile. Returning from `main` or exiting the last thread
also stops the simulator. Use `thrd_exit` to let other threads finish.
An ordinary infinite loop can still service interrupts and keeps running.

The HTML file embeds the completion addresses. For `djnz51 sim`, keep
the matching `.hex.map` beside the HEX file. Without a matching target
and image hash the profiler ignores completion addresses.

## Firmware console

The offline simulator opens **Console** on the first output byte. Click
**Console** to switch between output and memory inspection. Select a
source to filter the last 32 KiB of output. **Copy** copies all retained
text for that selection, including lines outside the visible area.
**Clear** discards the history.
**Reset** also discards queued input and restarts the CPU. On SB1 and BB3,
**Send line** queues UTF-8 bytes followed by a newline for UART0.

```sh
djnz51 sim -console primes.hex
```

The CLI sends raw firmware bytes to stdout and the profile to stderr
(including with `-json`). Use `-source NAME` to select a plugin channel or
`-source semihosting` for the firmware mailbox. By default all streams
appear in execution order. Queue bytes with `-input NAME=text`, repeating
the option for multiple channels. The browser discovers the same channels
and offers an input selector when several accept text. Use
`-steps` to allow enough time for the firmware to produce output.

To save the output and a machine-readable profile separately, run

```sh
djnz51 sim -console -json primes.hex > primes.txt 2> profile.json
```

With `-console`, the simulator can read the target from the adjacent
`.hex.map`. Semihosting requires the matching map from a
[`-semihosting` build](firmware.md#semihosting). The simulator checks the
image digest and reads the buffer when the flush instruction executes.
Host servicing adds no simulated cycles. A breakpoint on that instruction
stops before output. Resuming prints the buffer once.

For UART0 without a map, pass `-target efm8sb1` or `-target efm8bb3`.
Use `-input uart=hello` or `-uart-input hello` to queue incoming bytes. Reception starts when
the 8-bit receiver and baud clock are enabled. Firmware must clear RI
before the next frame arrives or that byte is lost.

### If nothing prints

* Try `-console -source semihosting` to require the mailbox. Rebuild
  with `-semihosting` and keep the map beside the exact HEX file.
  A newline or explicit [flush](firmware.md#semihosting) makes a
  short message visible.
* For a UART build use `-console -source uart` with an SB1 or BB3 target.
  Try the [UART test pattern](serial.md#examples) to check the channel.
* Increase `-steps` for a long calculation. Inspect the hottest PC with
  the matching [listing](listing.md) if the CPU is stuck polling a flag.
  Check whether the [selected plugin](#peripheral-plugins) models that device.

## Command-line profiling

Use `djnz51 sim -h` to list simulator options.

```sh
djnz51 sim -target efm8sb10f8g -steps 100000 -top 10 primes.hex
djnz51 sim -target efm8sb10f8g -break 0x0000 primes.hex
djnz51 sim -target efm8sb10f8g -steps 20000 -json primes.hex > profile.json
```

The profiler starts at zero and stops at [program completion](#program-completion),
a breakpoint or the step limit (default 100,000). JSON includes
`"Finished": true` on completion. Repeat `-break` to set
multiple addresses. The second example stops at the reset vector.
Use an address from your listing to stop later in the program. Use `-top 0` for all visited PCs. JSON always
includes the target, timing unit and complete profile. Each entry records hits, cycles and
successor counts keyed by decimal address. Interrupt entry cycles are
reported separately and included in total cycles. Peak SP is the highest
observed stack pointer, including its initial value. A single run cannot
prove the worst-case stack bound. Compare it with the static memory map.

## CPU model

The [CPU](../internal/emu) implements all 255 documented classic opcodes.
Opcode A5 traps on `classic` and executes as NOP on CIP-51. The debugger and profiler also stop when the
PC leaves the loaded image. Reads of unprogrammed code return FF. The
CPU models 256 bytes of internal RAM, four register banks, bit
addressing and separate code and external memory. The comparison profile
uses classic machine cycles of 12 oscillator periods. All EFM8 profiles estimate SYSCLK
counts from chapter 11 of the [SB1 reference manual](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=89).
A taken conditional branch costs one extra clock. Hover over a mnemonic
to see both costs. The profiler counts the actual branch outcomes.
The optimizer uses the same instruction table and estimates repeat counts.
These timings assume normal instruction fetch without additional stalls.

The bundled models and CPU-only simulations support the five classic
interrupt sources, nesting and RETI. The simulator reads
the priority bits from the selected target's priority registers. SB1, UB2 and classic have two
levels. BB3, LB1 and UB1 have four and support automatic SFR page save and
restore on interrupt entry and RETI when SFRPGEN is enabled. The highest pending priority wins, with
vector order breaking ties. RETI resumes the previous priority.
Requests are sampled at instruction boundaries. A write to IE or IP or
a RETI defers acceptance for one instruction. Entry costs two classic machine cycles or an estimated
five SYSCLKs on CIP-51, assuming minimum interrupt latency.

### Interrupt priority warnings

The simulator compares the priority accepted on interrupt entry with the
[handler declaration](interrupts.md#priority-warnings). It reports the first
mismatch per vector, including the handler location, entry PC and both
levels. Only interrupts delivered during the run can trigger this check.

The offline debugger displays warnings until reset. For `djnz51 sim`,
keep the matching `.hex.map` alongside the HEX file. The target and HEX
digest must match. Warnings go to stderr, or to the profile's `Warnings`
array with `-console -json`. Firmware output is unaffected.

## Peripheral plugins

The CLI and offline debugger automatically select a WASM peripheral
plugin for EFM8SB1 and EFM8BB31F64G. Both support oscillator readiness,
Timer 0 modes 1 and 2, Timer 1 mode 2, Timer 2 with interrupts, Timer 3
counting and UART0. SB1 also includes the ADC, touch, SMBus and RTC paths
described below. Unconnected analog inputs return zero and unconnected
SMBus devices do not acknowledge. Other targets default to CPU-only
simulation. Semihosting works independently on EFM8.

The djnz51 executable includes both models. To get standalone copies, download
`djnz51-<version>-plugins.zip` from the same [GitHub release](https://github.com/addrummond/djnz51/releases)
as your compiler. The ZIP works on all platforms. Extract it in your
project directory to get these files.

| File | Description |
| --- | --- |
| `plugins/sb1.wasm` | EFM8SB1 |
| `plugins/bb3.wasm` | EFM8BB31F64G |
| `plugins/mailbox.wasm` | [Example device](development/simulator-plugins.md#implementing-another-device) for plugin developers ([Go source](../internal/peripheral/testdata/mailbox/main.go)) |

With [hello.c](README.md#first-build) and the extracted `plugins/` directory
side by side, try selecting the SB1 model explicitly.

```sh
djnz51 -target efm8sb10f8g -semihosting -html -sim-plugin plugins/sb1.wasm -o hello.hex hello.c
djnz51 sim -console -sim-plugin plugins/sb1.wasm hello.hex
```

The compiler embeds the selected plugin in `hello.hex.html`. The CLI
selects its plugin independently when loading HEX. Replace the path in
both commands to try a custom model. The CLI uses wazero and the browser
uses its own WebAssembly engine. Both run the same CPU module. For long
simulations, try the offline HTML debugger if the CLI is slow.

A plugin controls peripheral reset values, SFR paging,
the MOVX @Ri page, interrupt sources and console channels. Use an existing
CPU profile with compatible timing and memory limits. Compiler interrupt
declarations and the register names shown in the debugger still use that
profile. No TinyGo installation or network access is needed to load
precompiled modules. Use trusted plugins. The firmware step limit cannot
interrupt an unbounded loop inside a plugin call. See the
[plugin interface](development/simulator-plugins.md) for register ownership,
clock scheduling and build instructions.

UART0 uses two Timer 1 overflows per bit. TI is set at the start of the
stop bit. The console observes the UART inside the chip, so it cannot
verify crossbar routing, pin configuration or physical baud accuracy.
Use SYSCLK or its internal divisors. External clocks and most peripheral
modes are outside these models. Polling an unmodelled peripheral can
run forever. The kit's LCD, buttons and other board hardware require
separate models.

Try [injecting a Timer 0 interrupt](interrupts.md#compiler-managed-vectors)
from the browser. Only sources enabled by the firmware can enter their handlers.

## Embedding the simulator in Go

The public [sim package](../sim/sb1.go) links the same device models
directly into Go applications so board callbacks can run in process.
For a custom device, implement [`sim.Device`](../internal/emu/cpu.go)
and pass it to `sim.NewWithDevice("classic", hexBytes, device)`. The
device can expose its own input queues and output callbacks. See the
[alarm example](../sim/device_test.go) for sleep and interrupt handling.

Use `sim.NewSB1` for EFM8SB10F8G or `sim.New("efm8bb31f64g", hexBytes, pins)`
for BB3. A host can run to an absolute SYSCLK deadline.

```go
m, err := sim.NewSB1(hexBytes, sim.Pins{
    ADC: func(channel byte) uint16 { return 512 },
})
if err != nil {
    return err
}
err = m.Run(m.Ticks()+sim.Hz/10, func() bool { return m.PC() == breakpoint })
fmt.Println(m, err)
```

Use one goroutine per machine or serialize access. Pins callbacks execute
synchronously. Return a ten-bit ADC code, a raw touch sample, or an ACK
for a seven-bit address or data byte. Observe port writes and STOP through
the other callbacks. Schedule external changes by running to the desired
tick and updating callback inputs between instructions. A running instruction
can cross the deadline. Sleep advances to the next scheduled event or the
deadline. Step executes one instruction, interrupt entry or sleeping event.
Reset retains the image and callbacks. Reset external devices separately.

For SB1, `sim.Hz` assumes 24.5 MHz. The supported paths include
high-frequency oscillator readiness, Timer 1 mode 2 as the UART0 baud
clock, Timer 2 auto-reload, Timer 3 counting, SMBus master transmission
with SI interrupts, ADC triggered by software or
Timer 3, single-pad CS0 averaging and comparison, indirect RTC capture, alarms
and low-power wake. Next reports the earliest scheduled deadline or MaxUint64.
Timers advance with instructions and are excluded from Next. Inspect PC,
Disassemble, RAM, page-zero SFR, Interrupts and the machine summary on a
timeout. Use a bounded Run even when waiting for a specific condition.

This subset assumes a fixed system clock, instantaneous RTC register access
and oscillator calibration, approximate conversion delays and nominal RTC
rates. It omits bus contention, slave reception, multi-pad scans and most
peripheral modes and interrupt sources. See the
[EFM8SB1 reference manual](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf)
for hardware behavior.
