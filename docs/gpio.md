# EFM8SB1 Port 0 GPIO

`<board/gpio.h>` builds a Port 0 configuration in a zero-initialized local plan.
The builder calls take a pointer to that plan and constant arguments.
Apply the plan by passing the local variable by name. Use this interface
to set selected mode and skip bits. Use [board configuration](board.md)
to check routing across the whole package.

```c
#include <board/gpio.h>

void configure_p0(void) {
    struct gpio_p0_plan plan = {0};
    gpio_p0_output(&plan, 2);
    gpio_p0_output(&plan, 5);
    gpio_p0_apply_page0(plan);
}
```

This requests push-pull mode and crossbar skip for P0.2 and P0.5. It
leaves the output latches alone. Pin indices here count from zero within
P0, independently of the physical package pad numbers.

| Builder | Request |
| --- | --- |
| `gpio_p0_mode(&plan, pin, push_pull)` | Set the output mode to push-pull with `true` or open-drain with `false`. |
| `gpio_p0_skip(&plan, pin, skip)` | Set the crossbar skip bit with `true` or clear it with `false`. |
| `gpio_p0_output(&plan, pin)` | Request push-pull and crossbar skip together. |

Pin indices of type `uint16_t` must be in the range 0–7. The builders check
the range before shifting. A plan can repeat the same request, but opposing
requests for the same register bit produce a compile-time error. Initialize a
fresh plan with `{0}` and use the builders to populate its masks.

## Applying a plan

- `gpio_p0_apply_page0(plan)` requires `SFRPAGE` to be `0x00`.
- `gpio_p0_apply(plan)` saves `SFRPAGE`, selects `0x00`, applies the plan, and
  restores the saved page. An empty plan leaves `SFRPAGE` untouched.

Both forms update `P0MDOUT` first and `P0SKIP` second, preserving bits outside
the plan's requests. Each register with requests receives one read-modify-write.
A register with no requests is omitted. [EFM8SB1 Reference Manual, §§ 12.4.8–9](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf#page=111)

Apply during board initialization. Set the digital input mode and output
latch to the board's required values and account for the crossbar enable and
peripheral assignments when using the pins as digital outputs. UART0, for
example, has fixed assignments on P0.4 and P0.5. When interrupts are enabled,
ISRs that change the SFR page must save and restore it, and the caller must
coordinate concurrent access to the port configuration registers. The two
register updates are separate hardware operations. [EFM8SB1 Reference Manual, §§ 3.1 and 12.3](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf)

## Compare with direct C

Build the [GPIO benchmark](../benchmarks/gpio/main.c) in four variants
from the repository root. This comparison uses a POSIX shell, Go and
`cmp`. Both comparisons should finish silently.
`GPIO_DIRECT` selects the matching direct C implementation. `GPIO_PAGED`
adds the page save, select and restore to either implementation.

```sh
out=$(mktemp -d)
go build -o "$out/djnz51" ./cmd/djnz51
"$out/djnz51" -target efm8sb10f8g -html -o "$out/gpio.hex" benchmarks/gpio/main.c
"$out/djnz51" -target efm8sb10f8g -DGPIO_DIRECT -o "$out/direct.hex" benchmarks/gpio/main.c
"$out/djnz51" -target efm8sb10f8g -DGPIO_PAGED -html -o "$out/paged.hex" benchmarks/gpio/main.c
"$out/djnz51" -target efm8sb10f8g -DGPIO_PAGED -DGPIO_DIRECT -o "$out/paged-direct.hex" benchmarks/gpio/main.c
cmp "$out/gpio.hex" "$out/direct.hex"
cmp "$out/paged.hex" "$out/paged-direct.hex"
```

The page-00 pair uses two immediate OR operations with mask `0x24` and
occupies 17 bytes including startup. The paged pair adds the same
`SFRPAGE` operations to both images and occupies 24 bytes.
Inspect `gpio.hex.html` or `paged.hex.html` for the calls that contribute
to each final register write.
