# EFM8 peripheral bindings

Include `<device.h>` to select the header for the compilation target.
All four EFM8SB1 profiles use [efm8sb1.h](../internal/cpp/include/efm8sb1.h).
The `classic` comparison profile has no device header. As with other
embedded headers, a project header on the include path takes precedence.

## Select the device in C

On EFM8 the compiler defines `__CIP51__`, the family macro (for example,
`__EFM8SB1__`) and the exact part macro (for example, `__EFM8SB10F8G__`)
to 1. The [device header](../internal/cpp/include/device.h) uses the
family macro. A project can use the part macro to reject an incompatible
pinout or memory size.

```c
#if !defined(__EFM8SB10F8G__)
#error This board requires an EFM8SB10F8G
#endif
#include <device.h>
```

A special function register (SFR) is addressed directly. Several registers
can share one address on different SFR pages. A C binding names an
address, and firmware selects the active page. [Interrupt handlers](interrupts.md#firmware-managed-vectors)
must account for the incoming page. Check the [simulator models](simulator.md#peripheral-plugins)
before relying on a register to change automatically.

## Busy Bee, Laser Bee and Universal Bee

The [BB3 header](../internal/cpp/include/efm8bb3.h) covers 231 byte registers,
20 word bindings, 174 addressable bits and 20 interrupt vectors. The
[BB3 manual](https://www.silabs.com/documents/public/reference-manuals/efm8bb3-rm.pdf)
describes the 812 fields. Masks, shifts and named values use the same
conventions as the SB1. For example, `TMR2CN0_TR2 = 1;` starts Timer 2
on either device. On the BB3, select page 0x00 or 0x10 first.

Read-only registers and bits are `const volatile`. For example, BB3
hardware clears `SCON0_RI` when the receive FIFO empties. A word binding
such as `TMR2RL` accesses two bytes. Use the individual byte bindings
when the peripheral requires a particular access order.

The [LB1 header](../internal/cpp/include/efm8lb1.h),
[UB1 header](../internal/cpp/include/efm8ub1.h) and
[UB2 header](../internal/cpp/include/efm8ub2.h) provide direct SFRs,
interrupt vectors, GPIO bits and selected core bit names. These family
headers cover the register index across variants. Check peripheral and
pin availability on your part before use. For example, LB10 has no DAC.
The headers omit most peripheral field constants and access qualifiers.
Consult the [LB1 manual](https://www.silabs.com/documents/public/reference-manuals/efm8lb1-rm.pdf),
[UB1 manual](https://www.silabs.com/documents/public/reference-manuals/efm8ub1-rm.pdf)
or [UB2 manual](https://www.silabs.com/documents/public/reference-manuals/efm8ub2-rm.pdf)
for access permissions, field encodings and multi-byte write order.

On UB1 the USB FIFO occupies the upper 1,024 bytes of the 2,048-byte
XDATA space. The [memory map](listing.md#memory-map) shows the remaining
1,024 bytes as available for C objects.

On UB2 the [device ID](https://www.silabs.com/documents/public/reference-manuals/efm8ub2-rm.pdf#page=40)
is available at XDATA 0x07F0–0x07FF after reset. These bytes are usable
RAM. Startup clears the allocated XDATA range. If firmware reads the ID
directly, check that XDATA usage stays at or below 2,032 bytes in each
build. A raw pointer to the ID does not reserve the range.

UB1, BB3 and LB1 use pages 00, 10 and 20 hex, plus 30 on BB3 and LB1.
UB2 uses pages 00 and 0F with `SFRPAGE` at 0xBF. A register visible on
several pages has one binding. Its `_PAGE` macro selects the first listed
page. Registers available on all pages need no page selection. For example,
on an LB12 with DAC0 enabled, write the low byte on its own page and
restore the previous page.

```c
#include <device.h>
void write_dac_low(uint8_t sample) {
    uint8_t saved = SFRPAGE;
    SFRPAGE = DAC0L_PAGE;
    DAC0L = sample;
    SFRPAGE = saved;
}
```

## Sleepy Bee

Register and field names follow the [EFM8SB1 reference manual, revision 0.1](https://www.silabs.com/documents/public/reference-manuals/EFM8SB1-RM.pdf).
The header defines 136 direct registers, 90 individual bit bindings,
11 indirect RTC addresses and 20 interrupt numbers. Check the pinout
and analog input availability for your package.

| Example | Meaning |
| --- | --- |
| `P1` | Volatile byte at direct address 0x90 |
| `P1_2`, `IE_EA` | Individually addressable bits |
| `TCON_TR1__BMASK` | Mask for a single bit |
| `CLKSEL_CLKDIV__FMASK`, `CLKSEL_CLKDIV__SHIFT` | Mask and starting bit of a multi-bit field |
| `CLKSEL_CLKDIV__SYSCLK_DIV_2` | Value already shifted into position |
| `TIMER1_VECTOR` | Interrupt number for `[[djnz51::interrupt(TIMER1_VECTOR)]]` |
| `RTC0CN0_ADDR` | Indirect RTC address for use with RTC0ADR and RTC0DAT |

Read-only registers and individually addressable read-only flags are
`const volatile`. The compiler cannot enforce individual access rules
when writing a mixed register as a byte. Observe reserved bits, flag
acknowledgement rules and required access order for multi-byte values.
Check the manual before using a read-modify-write operation.

### SB1 SFR pages

An SFR declaration fixes a direct address. Firmware selects the page.
For example, SBUF0 and P0DRV both use 0x99. To update P0DRV:

```c
#include <device.h>

void set_drive(void) {
    uint8_t saved = SFRPAGE;
    SFRPAGE = P0DRV_PAGE;
    P0DRV |= P0DRV_B2__HIGH_DRIVE;
    SFRPAGE = saved;
}
```

Registers common to both pages have no `_PAGE` macro. Coordinate page
changes with interrupt handlers, including inline assembly. Handlers that
use paged registers should save the incoming page, select the required
page and restore it before returning. The compiler does not insert page
switches or prove which page is active.

The assembly listing shows both names for ambiguous addresses when it
has no specific source binding. Immediate register writes can show
named field values. The [simulator](simulator.md) models register storage
on pages 00 and 0F and uses page zero storage for unsupported pages.
The [SB1 plugin](simulator.md#peripheral-plugins) models selected clock,
timer and UART0 behavior as well as indirect RTC capture and alarms.
