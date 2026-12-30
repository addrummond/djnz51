# Pi 3B SPI1 bench tests

Use an exclusively reserved EFM8SB10F8G, a verified restore image and
the [SPI1 CE2 wiring](../hardware.md#spi1-clock-with-concurrent-serial).
These tests use the native controller on GPIO16 and C2D on GPIO27.
Cross-compile on the host for a 64-bit Pi and copy both binaries from
`$out` to a working directory on the Pi. The temporary directory keeps
the Pi executable separate from the compiler you run on the host.

```sh
out=$(mktemp -d)
GOOS=linux GOARCH=arm64 mise exec -- go build -o "$out/djnz51" ./cmd/djnz51
GOOS=linux GOARCH=arm64 mise exec -- go test -c -o "$out/check" ./internal/probe
```

## Read-only tests

Run the following on the Pi. Each timed register read includes an address
frame and a data frame. The test alternates the family and revision,
checks every result against the initial stable pair and reports median,
99th percentile and maximum latency. Compare the same test idle and
under load. Record any frequency limiting with `vcgencmd get_throttled`.

```sh
export PATH="$PWD:$PATH"
export DJNZ51_PI_SPI1=efm8sb10f8g
DJNZ51_PI_READS=100000 ./check -test.v -test.run '^TestPiIdentity$'
DJNZ51_PI_READS=2000000 ./check -test.v -test.timeout 30m -test.run '^TestPiIdentity$'
DJNZ51_PI_PAUSE=1 ./check -test.v -test.run '^TestPiFrameGaps$'
```

The gap test suspends a child with SIGSTOP during address transmission,
turnaround, WAIT and data reception. The parent waits for the stop, then
sends SIGCONT after 1 ms, 100 ms, 1 s or 10 s. Each case checks 100 ID
pairs including the interrupted read. Keep the parent running so it can
resume the child. The SPI peripheral finishes each pulse before the stop.
A long pause between pulses does not exercise a target holding WAIT low
beyond the driver's timeout.

## Tests that replace firmware

Save the application before flashing. Use the [nine-byte loop](pico.md#destructive-sb10-tests)
for the debugger test. With the environment above, run on the Pi:

```sh
printf '%s\n' ':0900000053D9BF04A300F480FAF7' ':00000001FF' > loop.hex
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g -dry-run loop.hex
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g loop.hex
DJNZ51_PI_LOOP=efm8sb10f8g ./check -test.v -test.run '^TestPiLoop$'
```

The loop test verifies the image before exercising 2,000 attach/detach
cycles, 5,000 steps and 100 breakpoint sessions using all four comparators.

For concurrent output, use a board where UART0 TX on P0.4 is safe to
drive and connected to the Pi RX. Build on the host, then copy the HEX,
matching map and [check_dual.py](../../benchmarks/serial/check_dual.py) to the Pi.

```sh
mise exec -- go run ./cmd/djnz51 -target efm8sb10f8g -semihosting \
  -o dual.hex benchmarks/serial/dual.c
```

Start with the silent loop running. Capture UART in one terminal before
flashing in a second terminal. Allow both files to reach 800,002 bytes,
then stop both commands with Ctrl-C and run the checker.

```sh
djnz51 c2 console -transport spi-gpio -baud 115200 > uart.bin
djnz51 c2 flash -transport spi-gpio -target efm8sb10f8g -semihosting dual.hex > c2.bin
python3 check_dual.py uart.bin c2.bin
```

The checker independently verifies each stream against 200,000 expected
sequence numbers and a final short line. UART transmission occurs before
each corresponding C2 flush. A C2 halt pauses the producer of both streams.
Restore and verify the original image when finished.
