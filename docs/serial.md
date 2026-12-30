# EFM8SB1 Timer 1 and UART0 configuration

For a running transmitter, start with the [UART0 example](#examples).
For `printf`, add a [console writer](firmware.md#device-functions).
The helper below only sets the baud clock. The application selects the
oscillator, routes the pins and configures UART0.

Include [`<board/serial.h>`](../internal/cpp/include/board/serial.h)
on an EFM8SB1 target. `timer1_plan(sysclk_hz, rate_hz,
max_error_ppm)` selects an 8-bit auto-reload configuration given a
nominal SYSCLK and a requested overflow rate. `uart0_plan`
takes the same arguments with a baud rate in place of the overflow
rate. UART0 divides Timer 1 overflows by two.
[EFM8SB1 reference manual, Timer 1 mode 2](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=237)
[EFM8SB1 reference manual, UART0 baud rate](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=256)

```c
#include <djnz51.h>
#include <board/serial.h>

static void start_uart0_baud_clock(void) {
    uint16_t plan = uart0_plan(24500000UL, 115200UL, 5000UL);
    djnz51_consteval_assert(plan != 0);

    uint8_t clock = timer1_clock(plan);
    uint8_t reload = timer1_reload(plan);
    IE_ET1 = false;
    TCON_TR1 = false;
    TMOD = (TMOD & 0x0f) | TMOD_T1M__MODE2;
    if (clock == CKCON0_T1M__SYSCLK)
        CKCON0 |= CKCON0_T1M__SYSCLK;
    else
        CKCON0 = (CKCON0 & (uint8_t)~(CKCON0_T1M__BMASK | CKCON0_SCA__BMASK)) | clock;
    TH1 = reload;
    TL1 = reload;
    TCON_TF1 = false;
    TCON_TR1 = true;
}
```

Here `5000UL` allows 5,000 parts per million (0.5%) of divisor error.
For the requested 115200 baud the planner chooses SYSCLK and reload
`0x96`, giving 106 timer ticks per overflow.

The plan helpers compare the exact output frequencies
`sysclk_hz / (prescaler × ticks)` for Timer 1 and
`sysclk_hz / (2 × prescaler × ticks)` for UART0. They consider
prescalers 1, 4, 12 and 48 and a period of 1–256 ticks. For each prescaler
the two integer periods around the ideal period suffice because the
output frequency decreases as the period increases. Equal errors favor
the smaller prescaler and then the shorter period.

A zero plan indicates an invalid clock or rate, a rate outside the
achievable range, or an error above `max_error_ppm`. Valid clocks are
1–25,000,000 Hz and valid tolerances are 0–1,000,000 ppm, inclusive. A
tolerance of zero requires an exact rate. Tolerance covers the divisor
error at the supplied clock frequency. Account for oscillator and
peer-clock error when choosing a UART budget.

`djnz51_consteval_assert(plan != 0)` makes a failed selection a compile error
at the requirement. A runtime clock, baud rate or tolerance also fails
the requirement. Apply a successful plan with explicit register accesses
on SFR page 00. Load both the reload value (`TH1`) and first interval
(`TL1`) before starting Timer 1.
[EFM8SB1 reference manual, Timer 1 mode 2](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=237)

The apply sequence assumes exclusive use of Timer 1 and coordination
with any interrupt that accesses the relevant registers. Timer 0 must
be outside split mode because split mode assigns the Timer 1 run and
overflow bits to Timer 0. When Timer 1 uses a prescaled clock, the
`CKCON0.SCA` write also sets the prescaler for Timer 0. Coordinate that
choice with any Timer 0 user. Direct SYSCLK mode leaves the shared
prescaler field alone.
[EFM8SB1 reference manual, split mode and clock selection](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=238)
[EFM8SB1 reference manual, shared prescaler](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=244)

## Examples

The examples start from reset and select the nominal 24.5 MHz internal
oscillator. The [Timer 1 example](../benchmarks/serial/timer.c) polls the
overflow flag and toggles P0.0 at each observed overflow. Its nominal
overflow rate is 3987.63 Hz for a 4000 Hz request. The
[UART0 example](../benchmarks/serial/uart.c) disables reception during
setup, sets 8-bit mode with the reserved `SCON0` bit 6 at its reset value,
starts Timer 1 and enables reception. It sends `0x55` on P0.4 with a
nominal rate of 115566 baud for a 115200 baud request. P0.5 is UART0 RX.
[EFM8SB1 reference manual, oscillator setup](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=63)
[EFM8SB1 reference manual, UART0 pin assignment](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=101)
[EFM8SB1 reference manual, SCON0](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=258)

```sh
djnz51 -target efm8sb10f8g -o timer.hex benchmarks/serial/timer.c
djnz51 -target efm8sb10f8g -o uart.hex benchmarks/serial/uart.c
djnz51 sim -console -source uart -steps 10000 uart.hex
djnz51 -target efm8sb10f8g -DSERIAL_DIRECT=1 -o uart-direct.hex benchmarks/serial/uart.c
cmp uart.hex uart-direct.hex
```

Expect a run of `U` characters (ASCII `0x55`) without a newline. The
[simulator](simulator.md#peripheral-plugins) observes the UART inside the
chip. It cannot validate the pin routing. The `cmp` command should finish
silently in a POSIX shell.

`SERIAL_DIRECT` selects literal register settings in either example.
For the EFM8SB10F8G target, the plan and direct builds produce identical
images. Flash use including startup is 84 bytes for Timer 1 and 89 bytes
for UART0, with no RAM allocated beyond the register bank and zero stack
bytes in either example. The simulator checks the register changes and
their order. Physical timing is unverified. A hardware check can measure
the steady waveform on P0.0 and the UART bit period on P0.4.
