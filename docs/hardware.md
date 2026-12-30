# C2 programming, debugging and console output

Use `djnz51 c2` to program and debug EFM8SB1 or EFM8BB31F64G firmware.
To try the compiler first without a probe, use the [simulator](simulator.md).

## Choose a connection

| Hardware | Where to start | Transport options |
| --- | --- | --- |
| SI-DBG1015A | [Wire Simplicity Link](#simplicity-link), then [identify the chip](#identify-a-running-efm8) | `usb` (default) |
| SLSTK2022A, onboard chip | [Select MCU mode and build the RGB example](#slstk2022a-busy-bee-starter-kit) | `usb` |
| SLSTK2022A, separate target | [Wire the Debug header and select OUT](#program-an-external-target) | `usb` |
| Pico 2 as a probe | [Install the UF2 and wire the target](#raspberry-pi-pico-2) | `-transport pico -pico PORT` |
| Raspberry Pi running Linux | [Use a dedicated UART clock](#uart-clock) or [keep UART free with SPI1](#spi1-clock-with-concurrent-serial) | `-transport uart-gpio` or `-transport spi-gpio` |

The Pico and direct Pi paths are experimental. Specify transport options
after the C2 subcommand and before any image filename. Use the same
transport on each command. `c2 probe list` discovers USB debug adapters.
Select the Pico by its serial port instead.

## Before writing flash

1. Confirm the target is powered from one source, check the connections
   and close other clients using the probe. Run `c2 probe target` with
   your transport options. Check the chip marking as well as the family ID.
2. Keep a known-good image for recovery. [Verification with readback](#verify-efm8sb1-flash-against-a-hex-file)
   saves only addresses present in the input HEX. A sparse image can
   omit calibration or bootloader data.
3. Use `c2 flash -target PART -dry-run firmware.hex` with the exact part.
   A dry run **halts and restarts the chip** and reports which pages would
   change. Omit console and semihosting options for this step.
4. Check the plan before using [flash](#program-an-efm8sb1). Programming
   replaces application bytes and verifies the rewritten pages. Keep
   the probe connected and power stable until it finishes.

For an already running application, choose [UART, C2D or semihosted output](#stdout-options),
[attach a debugger](#hardware-debugging-on-a-running-efm8-experimental)
or [troubleshoot the connection](#troubleshooting).

## Simplicity Link

The SI-DBG1015A exposes separate USB interfaces for J-Link programming and
a virtual serial port (VCOM). Connect the target's C2 signals, reference
voltage and ground. For serial output, route target UART TX to the probe's
VCOM RX. Leave the adapter in voltage-sensing mode for a self-powered
target. See [UG548, sections 2–5](https://www.silabs.com/documents/public/user-guides/ug548-brd1015a-user-guide.pdf)
for wiring and power modes.

## Find the probe and listen

```sh
djnz51 c2 probe list
djnz51 c2 probe info
djnz51 c2 console -baud 115200 -duration 5s
```

Use `-sn` with the exact serial number from the list, including leading
zeros, if more than one adapter is present. The console receives raw 8N1
bytes on stdout. Diagnostics go to stderr. Omit `-duration` to listen
until interrupted. Discovery matches Silicon Labs USB devices with IDs
`1366:0105` and `1366:1024`. `probe info` reads the probe firmware and target reference
voltage directly over USB. The reported voltage can look normal with
the target disconnected. Check target power independently before flashing.
`probe info` leaves the serial interface available and does not reset or
halt the target. Close other J-Link sessions first.

Programming, verification, debugging and console capture use native Go
code without vendor tools. Only `probe dbgmode` invokes Simplicity
Commander to query or change a starter kit's debug routing. The
adapter console runs directly over USB using J-Link EMUCOM and the
Simplicity Link USB tunnel. Close other applications using the probe.
macOS uses ioreg and calls IOKit via the Go module
[purego](https://github.com/ebitengine/purego). Linux amd64 and arm64
use sysfs, usbfs and termios2. Windows uses WinUSB for the bulk interface
and the USB serial driver for VCOM. All three support `CGO_ENABLED=0`.
USB access and serial access can require separate OS permissions.

On Windows, run `djnz51 c2 probe list` to find the adapter serial
number and COM port. If the serial port appears in Device Manager but
the probe is missing from the list, check that the **BULK interface**
uses WinUSB. The COM port alone cannot program the target.

## Identify a running EFM8

```sh
djnz51 c2 probe target
```

Use `-sn` to select a probe when several are connected. This command
checks C2 support and the 1.8–3.6 V target reference, then reads
`C2DEVID` and `C2REVID`. It does not issue a reset, halt the CPU or
enter flash programming mode. You can keep `djnz51 c2 console` running.

If a different debug interface is active, the command stops before
accessing the target. For an EFM8 wired for C2, use
`djnz51 c2 probe target -select-c2` to switch temporarily. The command
attempts to restore the previous interface even if a register read fails.
If a freshly connected adapter reports no selected interface, `-select-c2`
leaves C2 active for subsequent verification or programming.

Several families can share a device ID. Check the board or package marking
for the exact flash size and part number before programming. Interpret
the raw revision byte using the corresponding reference manual.

| Device ID | Family |
| --- | --- |
| `0x25` | [EFM8SB1](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=261) |
| `0x28` | [EFM8UB2](https://www.silabs.com/documents/public/reference-manuals/efm8ub2-rm.pdf#page=305) |
| `0x32` | [EFM8UB1](https://www.silabs.com/documents/public/reference-manuals/efm8ub1-rm.pdf#page=358) |
| `0x34` | [EFM8BB3](https://www.silabs.com/documents/public/reference-manuals/efm8bb3-rm.pdf#page=393) or [EFM8LB1](https://www.silabs.com/documents/public/reference-manuals/efm8lb1-rm.pdf#page=391) |

## Stdout options

Choose how `putchar`, `puts` and `printf` send output from the target.
The build selects a [firmware output provider](firmware.md#choose-a-console).
The matching `c2` option selects how to capture it. For the SB1 examples
that use `hello.c`, use the [firmware example](firmware.md#semihosting)
with the watchdog setup, and check that the setup suits your board.

| Option | When to use it | Main cost |
| --- | --- | --- |
| [UART](#uart-stdout) | Continuous output, especially when interrupt timing matters | A UART and a TX pin |
| [Blocking C2D](#blocking-c2d-stdout) | Occasional messages with a Pi or Pico 2 and no spare UART pin | At the SB1 reset clock, about 22 ms per byte by default or 1.8 ms with Pico timing |
| [Semihosting](#semihosted-stdout) | Startup messages or output during interactive debugging without a UART | One hardware breakpoint and a CPU halt on each captured flush |

### UART stdout

Connect target UART TX to the probe's UART RX and connect ground.
Initialize the UART in firmware and supply a
[`[[djnz51::putchar]]` function](firmware.md#console-io) that sends each
byte. Compile without a `-stdout` flag. See the
[UART0 example](../benchmarks/threads/digits.c).

Use the [baud rate](#set-the-uart-rate) configured by the firmware.
To listen to a running board through the default USB adapter, run

```sh
djnz51 c2 console -baud 115200
```

To capture serial output when programming, add `-console` to `c2 flash`.
For example, on a [Pi with SPI1](#spi1-clock-with-concurrent-serial),
the UART opens before programming so it can capture startup messages.

```sh
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g -console -baud 115200 hello.hex
```

### Blocking C2D stdout

Use [blocking C2D output](firmware.md#blocking-c2d-output) for occasional
messages on EFM8SB1 without a UART, timer or breakpoint. Dedicate the
C2D line to P2.7 and the probe. The target UART TX connection is optional.
The [Pico 2](#raspberry-pi-pico-2) measures pulses on GP3 using PIO.
On a [directly wired Pi](#spi1-clock-with-concurrent-serial), the Linux
reader requests both edges and an input pull-up through GPIO v2 with
`spi-gpio` or `uart-gpio`. The `usb` transport lacks this capture mode.

```sh
djnz51 -target efm8sb10f8g -stdout=c2d -o hello.hex hello.c
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g -stdout=c2d hello.hex
```

Use Ctrl-C to release the pin before another C2 command. To attach
without resetting the board or opening a UART, run

```sh
djnz51 c2 console -transport spi-gpio -stdout=c2d -duration 10s
```

The console writes raw bytes and needs no map or baud rate. Capture
starts after the programmer releases the pin, so early output may be
lost. Each byte carries its own timing reference. The reader skips
malformed pulses and looks for the next character. Slow output sinks,
fast target clocks and scheduling delays can lose data. Use semihosting
to capture startup reliably.

### Semihosted stdout

For debug output over C2, compile with `-semihosting`. The compiler,
`c2 flash` and `c2 console` also accept `-stdout=semihosting`. Copy the HEX file
and its adjacent `.hex.map` to the machine with the probe. The map
identifies the target, breakpoint and mailbox. The CLI checks the HEX
digest before connecting. For the [Pi SPI1 connection](#spi1-clock-with-concurrent-serial),
add `-transport spi-gpio` before the image name in each C2 command.

```sh
djnz51 -target efm8sb10f8g -semihosting -o hello.hex hello.c
djnz51 c2 flash -semihosting hello.hex
```

Flash verifies the image and holds the CPU at reset until the output
breakpoint is armed. Use Ctrl-C to detach or add `-duration 10s` for a
timed capture. The console stays open after main returns. The following
commands attach to running firmware without programming or resetting it.
Use the exact image already on the board. Attaching does not verify flash
contents or recover earlier output.

```sh
djnz51 c2 console -semihosting hello.hex
djnz51 c2 debug -interactive -semihosting hello.hex
```

The terminal debugger handles output during execution and leaves three
hardware breakpoints for user code. Use `continue` to run and `detach`
to end the session. The standalone console writes raw bytes to stdout.
Serial options and stdin forwarding do not apply. No target UART or
additional application pins are needed.

Each [flush](firmware.md#semihosting) halts the entire CPU, including
interrupts and the thread scheduler, while the debugger copies the bytes.
Allow milliseconds per stop. Use UART when timing matters. During
continuous execution the debugger resumes the CPU before sending the
copied bytes to an asynchronous writer. A slow terminal or SSH connection
can lag behind. The host queues up to 1,024 chunks in order and reports
an error if the queue fills. Manual stepping leaves the CPU halted.
Clean detach removes the breakpoint, resumes execution and drains queued
output. A forcibly terminated debugger can leave the target stopped.

C2 semihosting and live debugging support EFM8SB1 and EFM8BB31F64G.
Use the onboard J-Link for the BB3 starter kit. The Pico debug firmware
requires EFM8SB1.

## Hardware debugging on a running EFM8 (experimental)

```sh
djnz51 c2 debug
djnz51 c2 debug -steps 10 -regs
djnz51 c2 debug -regs -iram 0x80:16 -xram 0:32
djnz51 c2 debug -break 0x0120 -break 0x0240 -timeout 3s -steps 1 -regs
```

Each of these one-shot commands briefly halts the CPU and resumes it before printing.
The debugger selects C2 without issuing a reset or programming flash.
Halting and single-stepping affect real-time behavior.

Choose instruction addresses from the listing for the exact image on
the board. Replace the example addresses with yours. Repeat `-break` up
to four times to run at full speed until the first matching instruction.
The command uses temporary hardware breakpoints and refuses to replace
enabled code comparators. The default wait is five seconds. On timeout
the debugger stops the CPU again to remove the breakpoints and resumes it.

Row zero is the PC at the breakpoint, or the initial PC if you omitted
`-break`. Each subsequent row gives the PC after one machine instruction.
The debugger removes its breakpoints before stepping. In the last example,
the register values show the state **after** executing the instruction at
the breakpoint. Omit `-steps` to inspect the state **before** it executes.

- `-regs` shows A, B, PSW, SP, DPTR and the active register bank.
- `-iram START:COUNT` reads internal RAM, including upper indirect RAM.
  Addresses 0–2 show the saved bank-zero registers.
- `-xram START:COUNT` reads on-chip XRAM at 0x000–0xFFF on BB31F64G
  or 0x00–0xFF on 4 KB and 8 KB SB1 parts. The 2 KB SB1 lacks XRAM.

Addresses and counts accept decimal or `0x` hexadecimal. IRAM ranges
must fit within 0–255. Register values and memory contents print in hex.

Ctrl-C finishes the current C2 exchange and requests cleanup. Losing the
connection or forcibly killing the process can leave the CPU halted or
a breakpoint armed. Close any other debugger before starting.

On Simplicity Link or the Pi with `-transport spi-gpio`, start a separate console before debugging to observe
serial output. The experimental `-transport uart-gpio` path shares the
UART with the console, so stop the console first.

### Interactive terminal

Run `djnz51 c2 debug -interactive` to attach and halt the CPU. It stays
halted between commands. Use instruction addresses from your own listing.

```text
(djnz51) regs
(djnz51) break 0x0120
(djnz51) continue
(djnz51) step
(djnz51) iram 0x80 16
(djnz51) xram 0 32
(djnz51) clear 0x0120
(djnz51) detach
```

Use `pc` for the current address, `step N` to execute N instructions,
`break` to list breakpoints, `clear` to clear all and `help` for syntax.
Startup flags such as `-regs` and `-steps` apply to the initial stop.
Startup breakpoints also remain in the session's list. EOF and Ctrl-C
end the session and request a resume.

### Hardware debugger in the browser

Build with `-html` and use the listing that matches the firmware on
the target. The debugger does not compare the image with flash.
A stale listing can show incorrect source locations and symbols.

```sh
djnz51 c2 debug -web firmware.hex.html
```

Open the printed loopback URL on the same computer. The page contains
source code and controls the probe, so keep the URL private. The target
keeps running until you click **Attach C2**. Click an instruction address
or a mapped C line number to toggle breakpoints. One line can map to
multiple instructions. If the selection exceeds four slots, choose
individual addresses. **Step** executes one machine instruction.
Click the **PC** value in the register display to return to the paused
instruction and its mapped source line without stepping.
The memory pane reads IRAM and, on supported parts, XDATA. Enter a hex
address and press Enter, or select a symbol. Memory writes, reset and
profiling are available in the offline simulator only.

In both interactive modes, **Continue** runs until a breakpoint or
`-timeout` (default 5 seconds), then leaves the CPU halted for inspection.
With no breakpoints it runs for the timeout. Continuing from a breakpoint
steps past the current instruction once before rearming the comparators.

Click **Detach** to resume the CPU and close the server. Closing the
tab also requests detach. If the page disappears without sending that
request, the server ends the session after 30 seconds without a heartbeat
between commands. A suspended background tab can trigger this timeout.
Ctrl-C in the terminal also closes the server.

## Transmit and receive

By default the console only listens. With the adapter's VCOM TX wired to
the target UART RX, use `-stdin` to transmit while receiving:

```sh
printf 'status\r\n' | djnz51 c2 console -stdin -duration 2s
djnz51 c2 console -stdin -port /dev/ttyACM0 -baud 115200
```

A pipe preserves every byte. Interactive input uses the host terminal's
line editing. EOF stops transmission and leaves the receiver listening.
The duration limits the whole session, including writes. The optional
`-port` on `console` selects a serial device directly instead of matching
a probe. With `flash -console -stdin`, transmission starts only after a
successful upload.

## SLSTK2022A Busy Bee starter kit

Connect the debug USB port, select AEM power and use **MCU** debug mode.
This routes the onboard J-Link to the onboard EFM8BB31F64G. For an
external board, use [OUT mode](#program-an-external-target).

Query the routing with `djnz51 c2 probe dbgmode` or select the onboard
chip with `djnz51 c2 probe dbgmode MCU`. These commands use
[Simplicity Commander](https://docs.silabs.com/simplicity-commander/latest/simplicity-commander-commands/kit-utility-commands).
Put `commander` on PATH. On macOS the CLI also checks the standard
Simplicity Studio application bundle. Alternatively, set the mode in
Simplicity Studio. Flash and debug commands leave routing unchanged.

The [RGB example](../benchmarks/slstk2022a/rgb.c) cycles the active-low
LED every half second and prints the color over UART0 at 115200 baud.
See [UG125, chapter 6](https://www.silabs.com/documents/public/user-guides/ug125-efm8bb3-slstk2022a-user-guide.pdf#page=14)
for LED and VCOM wiring. Flashing replaces the installed application.

```sh
djnz51 c2 probe list
djnz51 -target efm8bb31f64g -o rgb.hex benchmarks/slstk2022a/rgb.c
djnz51 c2 flash -target efm8bb31f64g -dry-run rgb.hex
djnz51 c2 flash -target efm8bb31f64g -console -duration 5s rgb.hex
djnz51 c2 verify -target efm8bb31f64g rgb.hex
```

Flash and verify check the BB31F64G derivative ID (1–4) after the
shared family ID. Application space ends at 0xF9FF. The security page
at 0xFA00–0xFBFF, including the bootloader and lock byte, stays untouched.
The console uses the OS serial settings when the kit rejects the admin
tunnel.

Add `-semihosting` to mirror the RGB messages over C2. The first command
below builds a separate image and map. The second captures output from
reset. The third attaches to the running program.

```sh
djnz51 -target efm8bb31f64g -html -semihosting -o colors.hex benchmarks/slstk2022a/rgb.c
djnz51 c2 flash -semihosting -duration 5s colors.hex
djnz51 c2 debug -interactive -semihosting colors.hex
```

Use `continue` to see output or `xram 0xff0 16` to inspect the last
16 bytes of XRAM. After detaching, use `djnz51 c2 debug -web colors.hex.html`
for the browser debugger. Semihosting output is available in the terminal.

### Program an external target

Power down before wiring the kit's **Debug** connector. Use a single
supply for the external target. Connect pin 1 (VTARGET) to the target
supply for voltage sensing, pin 2 to C2D, pin 4 to C2CK and pin 3 to
target ground. Ground pin 9 for cable detection. Pins 8 and 10 are the
pin-sharing signals. See [UG125, table 4.4](https://www.silabs.com/documents/public/user-guides/ug125-efm8bb3-slstk2022a-user-guide.pdf#page=10).
TX and RX are optional. Leave them disconnected for C2 semihosting.

Power up, select OUT and confirm the target family before flashing.
For multiple probes, add `-sn SERIAL` to each command. The following
example expects an EFM8SB1 (device ID `0x25`). Device ID `0x34` can
indicate the onboard BB3. If the result is `0xff`, check target power,
common ground and the clock and data connections.

```sh
djnz51 c2 probe dbgmode OUT
djnz51 c2 probe target -select-c2
djnz51 c2 flash -target efm8sb10f8g -dry-run firmware.hex
djnz51 c2 flash -target efm8sb10f8g firmware.hex
djnz51 c2 verify -target efm8sb10f8g firmware.hex
djnz51 c2 debug -regs -steps 2
```

For output without UART, build with `-semihosting` and use
`djnz51 c2 flash -semihosting -duration 5s firmware.hex` with the matching
map. To return to the onboard chip, run `djnz51 c2 probe dbgmode MCU`.

## Verify EFM8SB1 flash against a HEX file

```sh
djnz51 c2 verify -target efm8sb10f8g firmware.hex
djnz51 c2 verify -target efm8sb10f8g -o readback.hex firmware.hex
```

Verification uses native USB and C2 without Simplicity Studio. It **resets
and temporarily halts the target**, then restarts the firmware from reset.
It sends no flash erase or programming commands. On a read error or Ctrl-C
it still attempts to restart the target. Keep the probe connected through
the restart.

Use an exact part name for address validation and `-sn` to select a probe.
Flash and verify select C2 for the duration of the operation and restore
any previously active interface. Verification checks the family ID, reads every
address specified by the HEX file in blocks of up to 256 bytes, and skips
gaps. It reports the mismatch count and the first differing address and
values. A mismatch returns a nonzero exit status.

The optional `-o` creates a new Intel HEX file from the complete readback,
including when the comparison fails. It preserves the input address
ranges. It does not overwrite an existing file or save a partial read.
See [Silicon Labs AN127, section 3.2](https://www.silabs.com/documents/public/application-notes/AN127.pdf#page=19)
for the block read protocol.

## Program an EFM8SB1

Start with a dry run. Both commands pause the MCU and restart it on exit.

```sh
djnz51 c2 flash -target efm8sb10f8g -dry-run firmware.hex
djnz51 c2 flash -target efm8sb10f8g -console -baud 115200 firmware.hex
```

Without UART output, omit `-console -baud 115200`. For a firmware image
built with `-semihosting`, follow the dry run with [semihosted capture](#semihosted-stdout)
using the matching map.

The programmer checks the device family and flash capacity and reads
every affected page before the first erase. The dry run lists pages that
would change without erasing or writing flash.

Programming preserves unspecified bytes in each 512-byte page. Matching
pages are skipped unless you pass `-rewrite`. The reset vector page is
written last. The programmer refuses to write the lock byte or erase a
page containing a programmed lock byte. It reads back and compares every
rewritten page in full. See [AN127](https://www.silabs.com/documents/public/application-notes/AN127.pdf)
for the C2 programming protocol.

With `-console`, reception starts before programming and can include output
from the old firmware. The `-duration` timer starts after the upload.

USB transfers can abort during sustained C2 traffic on macOS. A failed
write can leave an incomplete image. Keep power and USB stable, back up
the affected pages and stop if the connection is unstable. After recovery,
use `c2 verify` to check flash before deciding whether to reprogram.

## Set the UART rate

```sh
djnz51 c2 probe vcom
djnz51 c2 probe vcom -baud 115200
```

The first command displays the stored and active rates. The second sets
the active rate with `--nostore` and confirms the result. The saved rate
returns after an adapter reset. The MCU's UART timing is set by firmware.

`c2 console` and `c2 flash -console` configure both the host serial port
and the selected adapter's target-facing UART. Both default to 115200 baud.
Use `-baud` to override it. With an explicit `console -port` path, only
the host serial port is configured.

## Control target power and reset the adapter

```sh
djnz51 c2 probe power
djnz51 c2 probe power off
djnz51 c2 probe power on
djnz51 c2 probe power cycle
```

Only use `on` or `cycle` when the adapter is the target's sole power
source. Never enable the supply with an attached battery or external
supply. See [UG548, section 4](https://www.silabs.com/documents/public/user-guides/ug548-brd1015a-user-guide.pdf#page=8).
The bare command queries the supply switch. A cycle requires the switch
to be on and holds it off for one second before switching back on.

```sh
djnz51 c2 probe reset
```

This reboots the **debugger** and waits for its USB serial number to
disappear and return. It interrupts adapter-supplied power and resets
temporary UART settings. For an adapter-powered board, use
`djnz51 c2 probe power on` afterwards. Reset and power switching are
explicit operations. Flashing never initiates either automatically.

## C2 wiring on the target board

For EFM8 in-system debugging with a Pi or Pico, fit a **1 kΩ pull-up
from C2CK / RST to the target's VDD** on the target board. This keeps
reset pulled high even when the probe is unplugged. Check the schematic
before adding one. Silicon Labs recommends 1 kΩ and specifies 10 kΩ
as the maximum in [AN124](https://www.silabs.com/documents/public/application-notes/AN124.pdf).

A dedicated C2D line needs no matching external pull-up. If either pin
also connects to application circuitry, check AN124 for the appropriate
isolation resistors. These serve a separate purpose from the reset pull-up.

## Raspberry Pi Pico 2

The experimental Pico transport uses a Pico 2 as a USB C2 probe.
Build the host and firmware from the same checkout. Install the
[pinned Go and TinyGo versions](../.tool-versions) with `mise install`
from the repository root. The host checks
the firmware protocol version before sending any C2 commands.

```sh
mise exec -- go build -o djnz51 ./cmd/djnz51
mise exec -- tinygo build -target=pico2 -o djnz51-pico.uf2 ./cmd/djnz51-pico
```

Put the newly built host executable on PATH. Hold BOOTSEL while plugging
the Pico into USB, then copy the UF2 to
the RP2350 drive. This replaces the Pico application. The drive disappears
and a USB serial device appears. Unplug USB before wiring the target.

With the USB connector at the top and BOOTSEL facing you, pins 1–20 run
down the left edge and 40–21 run down the right. See the
[official pinout](https://pip-assets.raspberrypi.com/categories/1005-raspberry-pi-pico-2/documents/RP-008301-DS-1-Pico-2-Pinout.pdf).

| Target signal | Pico physical pin | Pico function |
| --- | ---: | --- |
| UART RX (optional, for `-stdin`) | 1 | GP0, UART0 TX |
| UART TX (optional) | 2 | GP1, UART0 RX |
| GND | 3 | GND |
| SWCLK / C2CK / RST | 4 | GP2, PIO clock |
| SWDIO / C2D | 5 | GP3, bidirectional |
| VCC (optional) | 36 | 3V3 OUT |

Use short leads and a compatible 3.3 V target. Disconnect other programmers.
Pin 36 **supplies** power. Connect it to VCC only when the Pico is the sole
supply and the target is within its power budget. Leave pin 36 disconnected
for a separately powered target. The probe has no voltage sensing or level
translation. Check the [target board wiring](#c2-wiring-on-the-target-board).

Select the Pico explicitly. Use the actual serial path on macOS
(`/dev/cu.usbmodem…`) or Linux (typically `/dev/ttyACM0`).
On Windows, find the Pico under **Ports (COM & LPT)** in Device Manager.
Use the port name directly, including for numbers above 9. For example,
in PowerShell run `djnz51 c2 probe target -transport pico -pico COM4`.
Close any serial monitor using that port before opening the probe.
The following example assumes an EFM8SB10F8G.

```sh
port=/dev/ttyACM0
djnz51 c2 probe target -transport pico -pico "$port"
djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -dry-run firmware.hex
djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -console firmware.hex
djnz51 c2 verify -transport pico -pico "$port" -target efm8sb10f8g firmware.hex
djnz51 c2 debug -transport pico -pico "$port" -interactive
djnz51 c2 console -transport pico -pico "$port" -baud 115200
```

A single USB CDC port carries binary commands and responses. Close the
console with Ctrl-C before starting another command. UART uses 8N1 at
1200–115200 baud. Leave GP0 disconnected for receive-only use. To send
bytes, wire GP0 to the target UART RX and add `-stdin`:

```sh
printf 'status\r\n' | djnz51 c2 console -transport pico -pico "$port" -stdin -duration 2s
djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -console -stdin firmware.hex
```

With `flash -console`, the receiver starts before target reset is released.
Transmission starts after successful programming and reset release. EOF
leaves the receiver listening. The Pico drives GP0 only while sending a
chunk and leaves a weak pull-up between writes. USB polling introduces
gaps between chunks. Host stalls or sustained traffic can overflow the
UART receive buffer.

For [blocking C2D stdout](#blocking-c2d-stdout), select `-transport pico`
when compiling for faster transmission. The Pico decodes either timing
on GP3. PIO measures pulse widths and DMA buffers the results while
USB is busy. Use the same wiring as for debugging and stop the console
before another C2 command.

```sh
djnz51 -target efm8sb10f8g -stdout=c2d -transport pico -o hello.hex hello.c
djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -stdout=c2d hello.hex
djnz51 c2 console -transport pico -pico "$port" -stdout=c2d
```

For [semihosted stdout](#semihosted-stdout), omit the UART TX connection.
This [two-thread example](threads.md#computing-e-and-π-on-two-threads)
targets the EFM8SB10F8G. Build the image and map, check the dry run,
then run the final command to program and capture.

```sh
djnz51 -target efm8sb10f8g -max-threads 2 -semihosting -o digits.hex benchmarks/threads/digits.c
djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -dry-run digits.hex
djnz51 c2 flash -transport pico -pico "$port" -semihosting digits.hex
```

PIO clocks complete C2 frames, including data direction changes and
up to 4096 WAIT samples. Flash data travels in batches of up to 56 bytes. During semihosting,
the Pico polls C2 autonomously. It checks the stopped PC, copies the
mailbox and resumes the target without waiting for a USB request. Other
breakpoints stay halted for the debugger. The 8 KiB FIFO supports every
mailbox size from 1 to 127 bytes. A single flush can span USB packets.

The host drains the FIFO in order. If there is insufficient room for a
whole mailbox, polling pauses until space becomes available. The next
flush can therefore stall the CPU. Two seconds without a FIFO drain
ends polling with a timeout. Use matching CLI and Pico firmware (USB
protocol version 9).

Use one client at a time. The debugger sends a heartbeat every 750 ms,
including at the interactive prompt. After three seconds of silence or
when a new client connects, the powered Pico attempts to detach the
abandoned debugger. It checks the SB1 family and revision, restores
modified breakpoint registers, XRAM cursor and SFR page, and resumes
the CPU. Unread output can be lost. If cleanup fails, the next connection
reports the problem. Check the target before continuing. Recovery needs
working C2 and an uninterrupted probe power supply. It cannot distinguish
two parts of the same revision or roll back a flash operation.

If live polling returns an all-high status, the Pico attempts to realign
the clock and checks the SB1 device ID twice before continuing. This
recovery applies only to the status poll. Writes are never replayed.
If a C2 frame fails and the probe refuses further clocks, power-cycle
the probe and target before reconnecting.

See [Pico bench tests](development/pico.md) for timing checks, a
read-only overnight soak and recovery tests.

## Raspberry Pi wiring

### UART clock

The experimental `uart-gpio` transport uses the hardware UART TX line as
C2CK and one bidirectional GPIO as C2D. No SPI device or USB debugger
is required. It cannot sense voltage or control target power.

![Pi 3B wired for C2 using the UART and GPIO](pi-c2.svg)

View the board component side up with USB and Ethernet at the top.
The header runs down the left edge. Physical pin 1 is at the bottom
right of the header. See the [40-pin pinout](https://pinout.xyz/).

| Target signal | Pi physical pin | Pi function |
| --- | ---: | --- |
| VCC | 1 | 3.3 V |
| GND | 6 | Ground |
| SWCLK / C2CK | 8 | GPIO14, UART TX |
| Target TX | 10 | GPIO15, UART RX |
| SWDIO / C2D | 13 | GPIO27, bidirectional |

Power down the Pi and target before wiring. Disconnect any programmer
and battery. Connect VCC to pin 1 only when the Pi is the sole supply for a compatible
3.3 V target within the Pi's power budget. Pins 2 and 4 carry 5 V.
Check the [target board wiring](#c2-wiring-on-the-target-board).
Keep the UART dedicated to this connection. Any TX traffic can clock
or reset the target.

On Raspberry Pi OS, enable the serial hardware and disable serial login
under Interface Options in `raspi-config`, then reboot. Check access to
`/dev/serial0` and `/dev/gpiochip0` (usually groups `dialout` and `gpio`).
The driver requires Linux GPIO v2 and a hardware UART that reports
transmitter completion. The default GPIO line offset is 27. Use `-uart`,
`-gpiochip` and `-c2d` for different wiring.

Start with identification and receive-only serial output.

```sh
djnz51 c2 probe target -transport uart-gpio
djnz51 c2 console -transport uart-gpio -baud 115200 -duration 5s
```

For EFM8SB1 targets, check the image before writing. Verification and dry
runs halt and restart the MCU. They do not erase or write flash.

```sh
djnz51 c2 verify -transport uart-gpio -target efm8sb10f8g firmware.hex
djnz51 c2 flash -transport uart-gpio -target efm8sb10f8g -dry-run firmware.hex
```

Remove `-dry-run` to program changed pages. With `-console`, the UART
switches to reception after programming and can miss initial output.
Stop a running console before accessing C2. Do not use `-stdin` or
another program that writes to this UART.

At 1 Mbaud, one 8N1 byte of `0xff` gives a 1 µs low start bit followed
by nine high bits. The UART stays high during scheduling delays. The
host waits for transmitter completion before sampling or changing C2D.
See [AN127 §1.5](https://www.silabs.com/documents/public/application-notes/AN127.pdf#page=11).

### SPI1 clock with concurrent serial

The experimental `-transport spi-gpio` path uses the Raspberry Pi
`spi-bcm2835aux` controller. It has been tested on a Pi 3B. Follow the
power and UART setup above. With power disconnected, move **only C2CK
from pin 8 to physical pin 36 (GPIO16, SPI1_CE2_N)**. With USB
and Ethernet at the top this is the third pin down in the left column.
Keep C2D on pin 13 and target TX on pin 10 if used. Leave pin 8
disconnected unless the target has a separate compatible UART RX input.

Reserve SPI1 for C2. Other transfers on this controller can clock the
target. Leave GPIO17–21 free of other devices. Enable SPI1 and route
the native chip select after each boot on Raspberry Pi OS.

```sh
sudo dtoverlay spi1-1cs
sudo pinctrl set 16 a4
pinctrl get 16
djnz51 c2 probe target -transport spi-gpio
```

Skip the overlay command if `spi1-1cs` is already loaded. Check access
to `/dev/spidev1.0` (group `spi`) and `/dev/gpiochip0` (group `gpio`).
The debugger uses `pinctrl get 16` to check for `SPI1_CE2_N`.
Each one-byte transfer asserts the native select once. The requested
8 MHz rate gives a short C2 strobe and 200 kHz holds C2CK low for reset.
This relies on the AUX controller and driver. GPIO-controlled chip
selects can stay low too long under Linux scheduling delays.

Run these in separate terminals. The UART stays open when the CPU
halts and output can resume when it runs again.

```sh
djnz51 c2 console -transport spi-gpio -baud 115200
djnz51 c2 debug -transport spi-gpio -interactive
```

With this wiring, `flash -console` opens the UART before programming.
Use `-stdin` only with a separately wired target RX input.
See the [Pi SPI1 bench tests](development/pi-spi.md) for link stress,
process suspension and concurrent UART and semihosting checks.

### Direct transport recovery

Both direct transports require two consecutive matching device and
revision reads. Identification never resets the target. C2 WAIT and UART
transmitter polling each allow 250 ms. A long gap between polls can mean
the host was busy or suspended. For repeated timeouts without a long gap,
check target power and wiring for C2 WAIT, or UART configuration and
other serial clients for transmitter timeouts.

If a frame fails after verification or programming takes control of the
target, the driver releases C2D and resets the MCU with a UART break or
a slow SPI transfer. The command still fails and does not replay any writes. A reset
cannot restore a partially programmed page. Verify the image before
relying on the firmware.

An interrupted Pi debugger can leave the CPU stopped or a hardware
breakpoint armed. The Pi has no independent probe to clean up after
SIGKILL. On EFM8SB1, restarting through the flash interface during
`verify` can leave the comparators enabled. A physical C2CK reset clears
them.

## Troubleshooting

| Symptom | Check first |
| --- | --- |
| No adapter listed | Check the USB data connection and permissions. On Windows, [check the bulk driver](#find-the-probe-and-listen). For a Pico, specify its [serial port](#raspberry-pi-pico-2). |
| The starter kit finds the wrong chip | Query [MCU or OUT routing](#slstk2022a-busy-bee-starter-kit). Selecting C2 and selecting the physical chip are separate operations. |
| Reads return `0xff` or time out | Stop before flashing. Check target power and ground. Power down to check C2CK and C2D against the pinout for your adapter. |
| Flash succeeds but the console is silent | Match the firmware and [capture options](#stdout-options). Check the UART clock, baud rate and TX wiring. For semihosting, capture from reset with the matching HEX and map. |
| Debugging shows the wrong source line | Check the [listing](#hardware-debugger-in-the-browser) against the exact firmware build. Rebuilding without `-html` leaves an older HTML file in place. |
| A write was interrupted | Stabilize power and the connection, then [verify](#verify-efm8sb1-flash-against-a-hex-file) against the intended image. Resetting alone cannot restore missing bytes. |

## Reset the target

Confirm that restarting the application is safe. Choose the command
matching the wiring. The Pi or Pico pulses C2CK **before** identifying
the target, so recovery works even if a C2 frame was interrupted.

```sh
djnz51 c2 reset -transport spi-gpio
djnz51 c2 reset -transport uart-gpio
djnz51 c2 reset -transport pico -pico "$port"
```

The command sends one reset pulse, then checks for two matching device
and revision reads. If identification fails, the target may already be
running. Reset does not verify or repair flash. The separate
`c2 probe reset` command reboots a Simplicity Link adapter and can
interrupt target power.
