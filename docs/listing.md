# Interactive listings

Add `-html` to browse the linked image offline. For an output named
`primes.hex`, open `primes.hex.html` with JavaScript enabled.
The page embeds source text,
comments, inactive branches and paths. Treat it like the source tree
when sharing. Builds without `-html` leave the previous HTML untouched.

Select **Simulator** to run from reset, set breakpoints, edit RAM and
profile instructions. The [debugger guide](simulator.md) walks
through the [prime sieve](../benchmarks/primes.c). The listing embeds
the target's default [peripheral plugin](simulator.md#peripheral-plugins)
when available. To embed a different one, add `-sim-plugin path/to/device.wasm`
alongside `-html`. Rebuild the listing after changing the plugin.

## Where to look first

| Question | Action |
| --- | --- |
| What uses RAM? | Open the [memory map](#memory-map). Check the stack reservation and shared slots before adding up symbols. |
| Why is a source line missing from the assembly? | [Select the line](#navigate-source-and-assembly) and check for inlining, specialization or a removed branch. |
| Which instruction implements an expression? | Follow the source highlights and [inspect operands and register values](#read-the-assembly-notes). |
| What happened to a loop counter? | Look for [countdown or unrolling annotations](#reading-optimized-loops). |
| Which pins does my board use? | Open **Configuration** for a [board plan](board.md#try-moving-the-bus). |
| Does a faster build justify the extra bytes? | Compare [the same workload](speed.md#speed-selection) on both images. |

## Memory map

CODE is flash. DATA is the lower 128 bytes of internal RAM, directly
addressable by instructions. Upper IDATA is the upper 128 bytes, accessed
indirectly. The same numbers used as direct addresses select peripheral
registers (SFRs). XDATA is a separate address space, on chip on these
EFM8 parts. BIT objects share storage with bytes in DATA.

Select **Memory map** in the header to open the map in a new tab.
It shows occupied and free ranges in CODE, DATA, upper IDATA and XDATA.
XDATA capacity excludes dedicated peripheral memory such as the UB1 USB FIFO.
Expand **How C pointers encode these addresses** to see how a memory
address becomes a [pointer value](compiler.md#address-encoding-and-limits)
on the selected target.
The **Bytes** column reports actual storage. A compact pointer can occupy
fewer bytes than its C type. **Details** identifies compact pointers
and distinguishes automatic placement from explicit RAM region requirements.
Select a code address or frame name to open the corresponding assembly.
The stack reservation includes interrupt and helper costs. The BIT and
frame tables show how objects share bytes already counted in DATA.
**Shared slots** lists the automatic objects that reuse a reservation
in DATA, IDATA or XDATA. The full slot contributes once to regional
usage. Each other row gives the object's own range and names the slot
containing it. The simulator shows the current contents of the bytes,
which can belong to a different object at another point in execution.
SFR and SBIT list peripheral declarations separately from RAM.

The JSON map's `Recursion` entries identify the depth and whether it
was selected automatically. For packed frames, `Component` lists the
linked functions sharing the bound. `ResidentBytes` is the initial
allocation. Each suspension adds between `MinFrameBytes` and
`FrameBytes`, including the next activation's resident storage.
`StackBytes` gives the reservation. Zero-valued optional fields are
omitted. A named `Stack` identifies a [shared XDATA
reservation](compiler.md#recursion-in-xdata). Count it once across
entries with that name. Automatic `Depth` for a shared stack assumes
an empty stack and the largest frame. An explicit limit is a separate
cap. The top-level `Stack` and `StackPath` describe the internal
hardware stack in either mode.

## Reading optimized loops

Hover over a marked source line or select it for details. **Countdown**
means a byte counts the remaining iterations. For example, a loop with
`i` running from 0 through 15 can load 16 into R5 and finish each
iteration with `DJNZ R5`. **Strength reduced** means the compiler updates
a pointer or value each time around the loop. For `a[2*i + 1]` with byte
elements, the assembly can start at `&a[1]` and advance by two bytes.
**Test removed** explains a condition the compiler proved true or false.
**Folded to constant** marks a `thrd_current()` call resolved to a fixed
thread slot. Hover to see the value in each specialized copy.
**Unrolled** marks a loop whose body was copied. Assembly notes identify
each surviving copy and the substituted counter value.

The simulator and C2 debugger show read-only loop values alongside the
registers. In the example, R5 holding 10 gives `i = 6`. The value describes
the current body iteration, including when stopped just before `DJNZ`.
In a 256-iteration countdown the initial byte 0 represents 256. The
debugger uses the original sequence even for descending or non-unit steps.
It omits the value outside the loop or when it cannot match a single-entry
body to the counter setup and branch. Unrolled copies show the substituted
constant. These annotations occupy no space on the target.

## Navigate source and assembly

Click in either pane and press **⌘F** or **Ctrl+F** to search the current
C file or the full assembly listing. Search is case-insensitive. Use
**Enter** and **Shift+Enter** to cycle through results and **Escape** to
close search. Each pane remembers its own query.

Select a source line to highlight its instructions, even when they are
scattered across functions. The byte column sums their encoded lengths.
The arrows in the footer step through matches. Select an instruction to
see its source, or follow an underlined address to a branch or call
target. **Back** returns to the previous selection. Enter a decimal line
number or a hexadecimal address in the corresponding box and press Enter.

Select a function definition to jump to its entry. Click the function
name in the assembly header to return to the definition. The listing dims
unreachable functions and marks them **Unused — removed by compiler**.
Inlined functions remain visible even when they have no separate entry.

**Specialized** means the compiler knows an argument value or pointer
base. The assembly header shows known values such as `fmt = "%d\n"`.
An offset in a register tells you how the pointer is passed. If the offset
can vary, the listing shows the base plus the register. **Branch removed**
dims code the compiler proved unreachable during partial evaluation.
Within specialized functions, the listing also dims lines with no
instructions attributed to them. Their work may have been evaluated at
compile time or merged into another line. Hover for details.

Numbered links switch between specializations of one C function.
For example, if callers pass different constant lengths to an averaging
function, djnz51 can try a version for each length. It keeps a general
version for runtime lengths when needed and compares complete image sizes
before selecting a split.
**Inlined from** marks the start of a run from another function.

Hover over a mnemonic for a summary or click it to open the offline
instruction reference in a new tab. The reference includes the actual
operands and encoded bytes at the selected address.

## Read the assembly notes

Each assembly header shows argument and return locations, low byte first.
`A` is the accumulator,
`R0`–`R7` are registers, and hexadecimal addresses denote direct RAM.
In `commands → display_set_col::commands + R5`, the parameter points
into the caller's array and R5 holds the byte offset.
Constant arguments need no storage. A borrowed argument stays in the
caller's frame.

Hover over a register to highlight its definition in gold and uses in
green. The tooltip shows the expression when known. Highlighting follows
straight-line code through supported byte operations and stops at control
flow joins, ordinary calls and instructions with unknown effects.

A byte immediate can show the name of a unique literal macro on its
source line. When a temporary array is optimized away, a note such as
`out[3] = data[1]` connects the direct RAM write to its initializer.
Select **Shared code** beside an outlined call to see the helper with
that caller’s register values. The underlined address still jumps to
the shared instructions. Expanding a call leaves byte counts unchanged.

Open **Optimizations** beneath a function header to see recorded decisions,
including inlining, loop expansion, constant arguments and shared code.
The summary lists shared code size including the return instruction when
present. Each caller also pays for its own call instruction.

Inline comments explain unusual instruction sequences. For example,
`SUBB A,0xE0` subtracts the accumulator from itself and then subtracts
carry. This produces a byte mask of `0x00` or `0xFF`. An `ANL` with a
constant can then select zero or that constant without branching.

Instruction notes such as `0x79 v[1]` identify a direct operand and its
zero-based byte position, low byte first. Hover over a line number to see
the file, function and any truncated hint in full. Hints such as
**Store into digits[]** or **Read from digits[]** describe the C operation
at the start of an instruction sequence. The first instruction may just
set up the array index or address.

The status bar shows the source function and its enclosing function
after inlining. Optimizations can merge expressions or eliminate them.
A blank byte count means no instructions were attributed to that line.
Click a row marked **2 lines** or more to choose among its C source
locations. Shared bytes count towards each associated source line and
once in the assembly section total. A dot marks data or code without
a source location.
If two files contribute the same line number inside one function,
the listing leaves that ambiguous location unlinked.
