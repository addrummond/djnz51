# Inline 8051 assembly

Use `__asm__` as a statement inside a C function. djnz51 assembles the
instructions itself. A block stays together, in order, even when its
containing function is inlined.

All inline assembly is implicitly volatile. You may write `__asm__ volatile`
for compatibility with GCC, but it has no additional effect.

```c
#include <stdint.h>

uint8_t swap_nibbles(uint8_t x) {
    __asm__("SWAP A" : "+a"(x));
    return x;
}
```

The `+` says that the block reads and updates `x`. The `a` puts that
value in the accumulator for the duration of the block. djnz51 chooses
the function's calling convention separately. If the caller can send
and receive the byte in A, the entire function can be `SWAP A` and
`RET`. Otherwise djnz51 supplies the moves. Never rely on where an argument,
local or result happened to live in a previous build.

To test this example, append the following to the same file, save it
as `swap.c` and build with `-html`. The volatile objects let you inspect
the input and result even when the compiler inlines the call.

```c
volatile uint8_t input = 0x3c, result;
void main(void) {
    result = swap_nibbles(input);
    __halt();
}
```

```sh
djnz51 -target efm8sb10f8g -html -o swap.hex swap.c
```

Open `swap.hex.html`, select **Simulator** and click **Run**. When the
simulator pauses at `__halt()`, `result` should hold `0xc3`. Select the assembly statement
to see where the compiler loads and stores the operand.

## Operands

The four fields are the template, outputs, inputs and clobbers. Separate
fields with colons and omit unused trailing fields. Number operands
from zero, outputs first, or give them names in square brackets. A
read/write output counts once.

```c
uint8_t upper_nibble(uint8_t value) {
    uint8_t result;
    __asm__ volatile (
        "MOV A, %[input]\n"
        "SWAP A\n"
        "ANL A, %2\n"
        "MOV %[output], A"
        : [output] "=r"(result)
        : [input] "r"(value), "i"(15)
        : "a"
    );
    return result;
}
```

The compiler replaces `%[input]` and `%[output]` with distinct registers,
and `%2` with `#0x0F`. Do not add another `#`. Write-only outputs start
with `=`. Write them on every path that exits the block. All outputs
get distinct locations from other operands, so writing one early is
safe. The optional `&` in `"=&r"` makes that intention explicit.
Input-only operands are copies. Use `+` to pass a change back to C.

| Constraint | Location during the block |
| --- | --- |
| `a` | Accumulator A |
| `b` | B, including the implicit operand in `MUL AB` and `DIV AB` |
| `r` | One of R0 through R7 |
| `p` | R0 or R1, for example `MOV A, @%[addr]` |
| `d` | A private direct RAM byte in the function frame |
| `i` | Byte-sized integer constant expression, input only |
| `c` | Carry, with C truth conversion on input and 0 or 1 on output |
| `bit` | One bit of B, with the same truth conversion. Requires B to be free |

Use byte expressions and writable byte destinations. Cast wider
arithmetic explicitly, for example `"r"((uint8_t)(x + 1))`. The `p`
constraint takes a byte **address**. It does not convert a C pointer
or guarantee that a C object lives in IDATA. Use a C lvalue such as
`"+a"(buffer[i])` to let djnz51 handle memory placement.

Combine byte alternatives such as `"rd"` and `"rdi"`. The compiler tries a
literal immediate first when permitted, then the remaining alternatives
in order. Use `"i"` for a computed constant such as `3 * 5`. An empty
input constraint or a bare `=` or `+` lets djnz51 try a register, A, direct
RAM or an indirect register, and a literal input can become an immediate.
Use explicit constraints for implicit operands.

```c
uint8_t product_high(uint8_t x, uint8_t y) {
    __asm__("MUL AB" : "+a"(x), "+b"(y));
    return y;
}
```

## RAM operands

Use a C operand to access an object even when its [RAM region is
required](porting-from-c51.md#require-a-ram-region-only-when-necessary).

```c
#include <stdint.h>

[[djnz51::xdata]] volatile uint8_t buffer[64];

void swap_first(void) {
    __asm__("SWAP A" : "+a"(buffer[0]));
}
```

The compiler loads the XDATA byte into A and writes it back after the
swap. With `"+d"`, the instruction operates on a temporary in direct RAM
and the result still returns to XDATA. Neither operand exposes the
object's address. The `p` constraint still expects a numeric byte address.
Never hard-code a compiler-assigned address from a previous build.

## Instructions and side effects

Put one classic 8051 instruction on each line. Use `\n` inside C strings.
A semicolon starts an assembly comment through the end of that line.
Mnemonics, register names and labels are case insensitive. Use decimal,
hexadecimal (`0xFF` or `0FFh`) or binary (`0b11111111`) constants. Direct
addresses can name SFRs, including `ACC`, `B`, `DPL`, `DPH`, `P0` through
`P3`, `IE`, `IP`, `SCON`, `SBUF` and `TCON`. Write a bit as `P1.2` or
`ACC.7`. Use operands for compiler-managed RAM.

Labels are local to one block. Relative branches must fit a signed byte.
The following example executes exactly four NOPs and four decrements
inside the block. Setup and surrounding C instructions have separate costs.

```c
void pause(void) {
    __asm__("again: NOP\n"
            "DJNZ %0, again" : : "r"(4));
}
```

djnz51 reserves registers used by the instructions and treats the block as
a barrier for memory and flags. Optional extra clobbers include `"a"`,
`"b"`, `"r0"` through `"r7"`, `"dptr"`, `"dpl"`, `"dph"`, `"cc"` and
`"memory"`. Use operands for all values that cross the block boundary.
Keep related instructions in the same block if they communicate through
flags. The compiler accounts for the block's register use when deciding
which registers to save on interrupt entry.

In [banked handlers](interrupts.md#register-banks) and their callees,
`R0` through `R7`, indirect addressing via `@R0` and `@R1`, register
constraints and clobbers all refer to the active bank. Compiler-generated
operand moves follow that bank too. Direct scratch operands stay in the
function's frame. A numeric address such as `0x07` always denotes a
physical byte, even when R7 uses a different bank. Pass values through
operands and leave bank selection to the compiler. A write to the whole
PSW or either bank-select bit through a C binding, including an assembly
output, prevents a dedicated bank for that priority. The compiler still
expects bank 0 to remain selected in that case.

The assembler rejects calls, returns, jumps outside the block, computed
jumps, stack operations, direct SP or PSW access, bank changes and
assembler directives. It cannot check addresses reached indirectly.
Keep indirect writes away from compiler storage, register banks and
the stack. A memory clobber does not reserve an address.

Use `-html` to inspect the resolved operands. Each handwritten instruction
has an **inline asm** annotation, its own address and a link to the
statement. Breakpoints and instruction stepping work at those addresses.
