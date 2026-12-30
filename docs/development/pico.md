# Pico 2 bench tests

Build the [matching host and probe](../hardware.md#raspberry-pi-pico-2).
Use a dedicated EFM8SB1 and close other clients. Set `port` to the Pico
USB serial device. Run commands from the repository root.

* For a check with no target attached, use [UART loopback](#uart-loopback).
* For a connected board without replacing firmware, use the [read-only soak](#read-only-soak).
* For timing changes or destructive tests, review [framing](#framing-and-timing)
  and [restore requirements](#destructive-sb10-tests) first.

## UART loopback

Disconnect the target and jumper GP0 to GP1 (physical pins 1 and 2).
This checks binary stdin, multiple USB requests and reception after EOF.

```sh
dir=$(mktemp -d)
python3 -c 'import sys; sys.stdout.buffer.write(bytes(range(256)))' > "$dir/sent"
./djnz51 c2 console -transport pico -pico "$port" -stdin -baud 9600 -duration 3s \
  < "$dir/sent" > "$dir/received"
cmp "$dir/sent" "$dir/received"
```

Remove the jumper before reconnecting the target.

## Read-only soak

The production firmware can check the device and revision IDs continuously.
Each pair takes four C2 frames. The test checks every value on the probe,
stops on the first mismatch and compares host counts with probe counters.
It does not halt, reset or flash a running target. Keep the host awake.

```sh
DJNZ51_PICO="$port" DJNZ51_PICO_DURATION=8h \
  mise exec -- go test -count=1 -timeout=8h10m -v -run '^TestPicoSoak$' ./internal/probe
```

Omit the duration for one million frames or set `DJNZ51_PICO_FRAMES` to
a positive multiple of four. A duration takes precedence.

## Framing and timing

`go test ./internal/c2pio` interprets the PIO instructions and compares
wire events with the Go implementation. At 150 MHz system clock the
default divider of 15 yields a 10 MHz state machine, 800 ns clock low
and a sample instruction 400 ns after the rising edge. These are programmed
intervals. Use a scope to assess signal quality at the target.

Build alternate UF2s with one additional TinyGo flag at a time.

* `-tags=c2reference` uses Go framing with PIO clock pulses. Compare
  rates using the same soak command and wiring.
* `-tags=c2stress` enables timing changes and deliberate frame disruption.
  Use only on disposable targets. Add `DJNZ51_PICO_SWEEP=1` to the soak
  command for dividers 12 and 24 with sample delays of 3 and 6 ticks
  apiece, then the default setting. The count or duration applies to
  each setting. Reload production firmware after testing.

## Destructive SB10 tests

Keep a known-good restore image. These tests require an EFM8SB10F8G
running a dedicated loop. Flashing replaces application code. The loop
disables the watchdog and executes five instructions without pin I/O.

```sh
printf '%s\n' ':0900000053D9BF04A300F480FAF7' ':00000001FF' > loop.hex
./djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g -dry-run loop.hex
./djnz51 c2 flash -transport pico -pico "$port" -target efm8sb10f8g loop.hex
DJNZ51_PICO="$port" DJNZ51_PICO_LOOP=efm8sb10f8g \
  mise exec -- go test -count=1 -v -run '^TestPico(Loop|Abandon)$' ./internal/probe
```

The tests verify the loop first. They exercise repeated halt/resume,
check single-step PCs against the encoded loop, rotate hits across four
comparators and abandon debug sessions at different points.

Use the same environment and select one additional test at a time.

* `TestPicoFaults` requires `DJNZ51_PICO_FAULTS=1` and the stress build.
  It injects 1–11 extra clocks and resets the MCU with breakpoints armed.
* `TestPicoInterruptedProgram` requires `DJNZ51_PICO_BACKUP` set to a
  new writable .hex path. It saves page 1, erases it, disconnects during
  a block write and attempts to reprogram and verify that page. The
  loop runs entirely from page 0. Keep the backup until verified.

Restore and verify the intended application before returning the board
to service. A host disconnect leaves the probe powered. These checks
do not simulate power loss.
