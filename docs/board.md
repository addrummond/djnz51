# Board configuration

Use `<device.h>` for registers and bit definitions. Use `<board/config.h>`
to describe a pinout and have the compiler check routing, build masks
and show the result in the HTML listing. The library ships in the compiler.
The supported package is the EFM8SB10F8G-A-QFN20. The indices in
`.pins` are physical package pad numbers. For a change to individual
Port 0 bits, use the smaller [GPIO interface](gpio.md) with port bit
numbers instead.

Start with [the two-mode example](#try-moving-the-bus), check
[pin ownership](#pin-and-peripheral-ownership) and choose how to
[apply the configuration](#applying-a-configuration).

## Code size and runtime cost

The library aims for zero-overhead configuration. When you supply a constant
board configuration, djnz51 uses **partial evaluation** to run the planner's
C code at compile time. This resolves pin assignments, crossbar routing,
register masks and peripheral settings. The firmware applies the
settings directly, without running the planner or storing a pin table.
Configuration checks and HTML listing metadata use no target flash or RAM.

Expect code size comparable to hand-written register assignments. The
exact byte count depends on how djnz51 optimizes the whole program.

## Try moving the bus

Build the [run and sleep example](../benchmarks/board/main.c) from the
repository root.

```sh
djnz51 -target efm8sb10f8g -html -o board.hex benchmarks/board/main.c
```

Open `board.hex.html`, choose **Configuration** and select pad 1.
The diagram highlights both bus pins. Follow the source links to the
pin assignment, planner or caller. Switch to mode 1 to see the same pad
after the application parks the bus. The diagram describes the requested
state at compile time. To inspect register writes, set [simulator
breakpoints](simulator.md#try-the-debugger) before and after each
`board_apply` call. Changing the source changes the physical routing if
the image is flashed. Use the listing alone for this experiment.

```c
static const struct board_config run = {
    .package = PACKAGE_QFN20,
    .pins = {
        [1] = SMB0_SCL,
        [2] = SMB0_SDA,
        [10] = ANALOG_INPUT,
        [14] = GPIO_HIGH,
    },
    .smbus = { .mode = SMBUS_MASTER, .timebase = TIMER2_LOW },
};
```

In a copy of the example, replace the first two assignments in `run`
with `[1] = SMB0_SDA, [20] = SMB0_SCL,` and rebuild using the copy.
Inspect mode 0 again. The bus moves from P0.0 and P0.1 to P0.1 and P0.2.
`P0SKIP` changes from `0xFC` to `0xF9`. Swapping SDA and SCL on the
same two pins fails because the crossbar assigns SDA first.

## Pin and peripheral ownership

Use physical pad numbers from [the SB1 datasheet, table 6.1](https://www.silabs.com/documents/public/data-sheets/efm8sb1-datasheet.pdf#page=37).
The planner reserves pads 3, 4, 5, 6 and 12 for power, ground, reset
and debug. It skips unbonded P1.4. Give each mode a distinct integer
`.mode` from 0 to 255. The default is 0.

| Role | Effect |
| --- | --- |
| `PIN_UNUSED` (default), `GPIO_INPUT` | Released digital input, skipped by the crossbar |
| `GPIO_LOW`, `GPIO_HIGH` | Push-pull output with the specified latch, skipped |
| `ANALOG_INPUT` | Analog mode on an ADC-capable pad, skipped. Select the ADC channel separately. |
| `ANALOG_PARK` | Analog mode with the digital driver off, skipped |
| `GPIO_FREE`, `OPEN_DRAIN_LOW`, `ANALOG_FREE` | Leave the skip bit clear for a released input, low open-drain output or analog pad. Only use spare positions after routed signals. |
| `SMB0_SDA`, `SMB0_SCL` | Released open-drain bus pins. Provide external pull-ups. |
| `UART0_TX`, `UART0_RX` | Fixed P0.4 and P0.5 with `.uart = UART_FULL` |
| `UART0_RX_GPIO_LOW` | Explicit push-pull P0.5 GPIO use with `.uart = UART_TX_ONLY`. Keep the receiver disabled. |
| `CEX0_OUT` | First PCA output with `.pca_outputs = 1` |

UART takes its fixed pins first. SMBus and then CEX0 consume the remaining
unskipped pins in port order. The library checks both directions of each
assignment. It supports one SMBus master, UART0 and CEX0. It does not
choose free pins automatically.

Select a running SMBus source with `TIMER0_OVERFLOW`, `TIMER1_OVERFLOW`,
`TIMER2_HIGH` or `TIMER2_LOW`. The caller sets up clocks and timers.
Routing UART alone makes no baud request. Set `.uart_timer1 = 1` for
fixed Timer 1 baud generation. If SMBus also uses Timer 1, verify that
one overflow rate serves both clients and specify
`.timer1_share = TIMER1_UART_SMBUS`. Set `.timer1_retuned = 1` if the
application changes that timer at runtime. The planner rejects that
combination with either fixed client, even when sharing is explicit.

## Applying a configuration

Call `board_apply(&run)` at the beginning of a setup function. The macro
saves SFRPAGE, selects page zero, writes both ports and the crossbar,
starts SMBus if requested and restores the page. It assumes full port
ownership, reset settings for unused crossbar functions and an idle bus.
Stop active peripherals and clear any stale PCA routing before changing
ownership. A disabled route alone does not stop a running peripheral.
Coordinate page and register changes with interrupt handlers.

For a transition that needs different ordering, start with a zeroed
`struct board_plan p = {0};` and call `board_resolve(&p, &run);`.
On page zero, `board_ports_page0(p, 0)` applies the ports and routing
without starting SMBus. Pass 1 as the second argument to retain the P0
latch, both skip masks apart from P1.4, and XBR1 and XBR2. Use retention
only when the incoming routing is compatible. The listing flags these
values as retained or dependent on the entry path. Use a local plan name
and a constant retention flag. Keep runtime waits in separate functions.

| Header | Scope |
| --- | --- |
| [board/gpio.h](gpio.md) | Individual P0 mode and skip changes |
| [board/timer.h](serial.md) | Timer 1 divisor search, Timer 2 reload and restart, Timer 3 restart, exact timer clocks and modes |
| [board/serial.h](serial.md) | UART0 baud search |
| [board/smbus.h](../internal/cpp/include/board/smbus.h) | SMBus master source and enable |
| [board/system.h](../internal/cpp/include/board/system.h) | Watchdog, oscillator, clock, PCA channel, RTC indirect write, ADC and interrupt setup |

The low-level helpers use page zero. The application owns watchdog policy,
RTC unlocking, peripheral readiness, interrupt order and power sequencing.
Use [compile-time assertions and metadata](configuration.md) to extend
the planner. Define `BOARD_NO_METADATA` to compare a build without board
publications. Configuration checks still run.
