# Peripheral configuration library

[Board configuration](../board.md) documents the firmware interface.
The [public example](../../benchmarks/board/main.c) exercises two modes
on the EFM8SB10F8G-A-QFN20. The C source owns both the pinout and the
peripheral requests.

## Board planning

* Keep direct register access independent of the library. Generate
  register bindings from [device tables](../../internal/device/efm8sb1.go).
  Use the same family selection macros in
  [board/detail/target.h](../../internal/cpp/include/board/detail/target.h).
  Embed the directory in [the preprocessor](../../internal/cpp/cpp.go).
* Put package facts and fixed capabilities in
  [board/detail/efm8sb1.h](../../internal/cpp/include/board/detail/efm8sb1.h).
  The pad order comes from [datasheet table 6.1](https://www.silabs.com/documents/public/data-sheets/efm8sb1-datasheet.pdf#page=37).
  Keep application names, external wiring and mode changes in the firmware.
* Resolve into a zeroed local plan with [ordinary C helpers](../../internal/cpp/include/board/config.h).
  Validate both directions of the crossbar assignment and reject
  undeclared sharing. Keep the host-testable computation free of volatile
  accesses. Use [static inline helpers](../compiler.md#header-definitions)
  and immutable tables. Use external inline definitions when identity
  matters across files.
* Apply the plan in explicit hardware order. A pin's requested role and
  the writes needed to enter a mode are separate. A retained latch may
  have changed in application code. Never infer its live value from the
  last planned write. Keep interrupt coordination, power sequencing,
  handoffs and runtime retuning in the application.
* When adding a target, preserve public names for common operations.
  Test the same peripheral calls against both families, supply the
  package-specific assignments and diagnose unavailable capabilities.

## Compile-time records

The parser retains two literal names and three expressions in a
metadata statement. Semantic checking rejects side effects and
noninteger operands. Lowering emits a generic IR operation with three
temporary operands. Only the library and the listing know the pin schema.

[Call evaluation](optimizer.md#call-evaluation) stages publications
with the current rewrite. Failed calls roll back to the previous record
count. Publishing calls bypass scalar result memoization. Merge only
facts from successful rewrites whose owners survive reachability.
The [merger](../../internal/ir/metadata.go) uses program order and
checks value, signedness and width for each key.

Resolve stable statement IDs to current source lines. A direct read of
an explicitly initialized CODE field also carries the initializer location.
Computed values can fall back to the planner call. Linked templates exclude
the output records from machine-code identity and refresh them from the
current evaluation on reuse. The listing uses the preprocessor's source
snapshot even for statements with no surviving machine instruction.

The [offline viewer](../../internal/listing/listing.html) displays every
schema as a table. For `sb1.pin.v1` the group is a mode and the item is a
physical pad. Preserve the numeric values of `enum board_role` when adding
roles, or version the schema. The `sb1.transition.v1` records distinguish
full and retained entries into the same mode. The diagram is read-only.
A future editor should change only unambiguous literal initializers and
rebuild before displaying the result.

## Verification

Start with the board, timer, GPIO and metadata checks from the repository
root. Keep these tests runnable without vendor tooling.

```sh
go test -count=1 -run 'Board|Serial|GPIO|Metadata' ./internal/mcs51 ./internal/ir ./internal/listing
```

Then run the [standard suite](testing.md) and the optional [Clang
integration check](testing.md#clang-integration).

* [Board tests](../../internal/mcs51/board_test.go) compare routes against
  a physical-pad model and direct C. Check invalid assignments, shared
  timers, third claimants, both header orders, host arithmetic and the
  standalone device interface. Compare complete linked flash, RAM, stack
  and simulated writes for one and two translation units.
* [Timer tests](../../internal/mcs51/serial_config_test.go) enumerate
  divisors independently. [GPIO tests](../../internal/mcs51/gpio_test.go)
  cover masked updates and source attribution.
* Exercise [metadata evaluation](../../internal/ir/metadata_test.go),
  [cache reuse](../../internal/mcs51/cache_test.go) and
  [initializer links](../../internal/listing/listing_test.go). Check both
  publication settings and both listing settings. Move the bus and verify
  that the diagram, masks and ordered writes agree.

### Integration checks

Use the [two-mode board example](../../benchmarks/board/main.c) as
a public fixture. Compare complete builds with the same target and
options. For tests with application firmware, keep private sources,
generated listings and reference traces outside the repository.

| Transition | Checks |
| --- | --- |
| Reset to run | Check watchdog setup, latches, output modes, crossbar routing and timer startup. |
| Run to sleep | Stop active peripherals before parking the pins. Check which latches and routes are retained. |
| Sleep to run | Vary the incoming register state and readiness delays. Verify restored settings and interrupt enables. |

Compare ordered register writes, including SFR page selection and
restoration. Account for live counters separately. On hardware, measure
pin levels, bus timing and sleep current. Repeat sleep and wake cycles
to check that each transition restores the expected state.
