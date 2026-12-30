# Analyzing firmware with Clang

Run checks directly against the C files you edit. Use a recent Clang with
C23 syntax and the MSP430 target. No MSP430 SDK, linker or hardware is
needed. Run these examples from the repository root after
[building djnz51](../README.md#installation). For an installed binary,
use `djnz51` in place of `./djnz51`.

| Goal | Option |
| --- | --- |
| Check syntax and warnings once | `-clang` |
| Investigate path-dependent bugs | `-clang-analyze` |
| Configure clangd or clang-tidy without running either check | `-clang-db DIR` |

## Command line

```sh
./djnz51 -target efm8sb10f8g -clang benchmarks/primes.c
./djnz51 -target efm8sb10f8g -clang-analyze benchmarks/primes.c
```

* `-clang` runs `clang` from PATH with `-Wall -Wextra -fsyntax-only`.
  Clang reports the original file, line and column. It checks every file,
  even if an earlier file has errors.
* `-clang-analyze` runs the Clang Static Analyzer. It can follow paths
  through branches and report how a value reached a use uninitialized.
  Findings appear as text in the terminal. Run both commands if you want
  both sets of diagnostics.
* Warnings normally leave the exit status at zero. A failed Clang invocation
  makes the command fail. Use `-clang-arg=-Werror` to enforce compiler
  warnings in CI. Static analyzer findings can still exit successfully.
* Repeat `-clang-arg` to pass individual arguments. For example, to review
  narrowing conversions and shadowed names, use

  ```sh
  ./djnz51 -target efm8sb10f8g -clang \
      -clang-arg=-Wconversion -clang-arg=-Wshadow benchmarks/primes.c
  ```

For your project, reuse the firmware build's `-target`, `-I`, `-D` and
source list. Keep `-threads N`, `-semihosting` or `-stdout=c2d` when
those options select conditional code. Put options before the first
source. Omit `-o`, `-html`,
`-profile` and `-trial`. Analysis leaves firmware and listings alone.
Without `-clang-db` the analysis headers live in a temporary directory.

## Editors and clang-tidy

```sh
./djnz51 -target efm8sb10f8g -clang-db . benchmarks/primes.c
clangd --check=benchmarks/primes.c
clang-tidy -p . benchmarks/primes.c
```

`-clang-db DIR` writes `compile_commands.json` and the companion
`.djnz51-clang/` headers under DIR. It works with just the djnz51 binary.
Combine it with either check to update the editor configuration at the same
time. The database always contains syntax-check commands.

Use the project root for automatic clangd discovery. If you already have
a compilation database, djnz51 refuses to replace an unrelated one.
Use a separate directory such as `-clang-db build/firmware` and point
clangd at it with `--compile-commands-dir=build/firmware` or add this
to the project’s `.clangd` file:

```yaml
CompileFlags:
  CompilationDatabase: build/firmware
```

Keep both generated paths out of version control. They contain local paths
and can include values from `-D`. Regenerate after changing the target,
source list, defines, include paths, warning flags or djnz51 version.
Ordinary source and header edits need no regeneration.

## What Clang sees

Clang uses its MSP430 frontend for unsigned plain char, 16-bit int and
pointers, 32-bit long and 64-bit long long. In particular, it cannot model
the [three-byte pointers](compiler.md#address-encoding-and-limits) on
EFM8BB31F64G and EFM8LB12F64E. The commands request short
enums, byte-packed structs and signed wrapping arithmetic. C23 syntax
allows attributes and bool. The forced header sets `__STDC_VERSION__`
to djnz51's C11 baseline. The commands define `__DJNZ51__` and the selected
device macros. Project include directories take precedence over the
embedded headers. Host SDK headers are excluded.

* The forced header maps `inline` to Clang's `unused` attribute so Clang
  can check header variables and function bodies independently. Use
  djnz51 to check [inline linkage](compiler.md#header-definitions) across files.
* The generated device bindings appear as external volatile objects.
  Clang ignores unknown attributes, including interrupt, placement and
  speed annotations. It cannot check page selection or interrupt races.
* Clang models `__float24` as `float`. Check 24-bit rounding, type
  selection and sizes with djnz51. Clang also uses its own
  `double` and `long double` formats. It cannot check djnz51's six-byte
  layout, exponent limits or rounding.
* Clang models `__int24` and `ptrdiff_t` as `long`. Use the limit macros
  or explicit casts in shared sources. Expect differences in narrowing,
  overflow, `sizeof`, `_Generic` and layout. Scalar alignment, bit fields
  and enum types can also differ.
* Clang checks atomic and variadic operations with its builtins. Older
  Clang versions may require the two-argument spelling of `va_start`.
  It checks the expression in `__djnz51_consteval_assert` without enforcing
  compile-time evaluation.
* `nop()` and `__asm__(...)` are stubs. Assembly inputs and outputs are
  invisible, which can produce spurious unused or uninitialized warnings.
  Omit the optional `volatile` after `__asm__` so the macro matches.
  All djnz51 assembly statements are implicitly volatile.

Always build with djnz51 as well. Clang checks translation units individually
and accepts language features outside the supported subset. The firmware
build validates whole-program constraints, assembly, memory and code size.

When troubleshooting a project, `clangd --check` also exercises editor
refactorings. If it reports overlapping replacements in a macro expansion
during `SwapBinaryOperands`, repeat the check with `--tweaks=none` to
isolate parsing and configuration errors.
