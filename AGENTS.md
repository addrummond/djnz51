# Working on djnz51

## Find the right layer

* Follow the [frontend guide](docs/development/frontend.md) for grammar,
  type checking and lowering. Keep syntax in `internal/parse` independent
  of IR generation. Test both parsing and the resulting semantics.
* Read the [optimizer guide](docs/development/optimizer.md) before changing
  layout, register allocation or cache reuse. Check complete linked images
  with all translation units together. Include startup, tables and stack
  costs in comparisons.
* For peripheral changes, edit the Go device tables and [regenerate the
  header and debugger](docs/development/README.md#peripheral-data).
  Changes to the CPU or browser bridge also require [rebuilding the
  embedded simulator](docs/development/testing.md#rebuilding-the-offline-simulator).

## Verify changes

Use the versions in `.tool-versions` with mise. Run focused tests during
development, then `go test ./...` and `go vet ./...` for code changes.
Use the [testing guide](docs/development/testing.md) for optional tools
and [probe methodology](docs/development/historical-bugs.md) for compiler
regressions. Keep a small reproducer with an independent expected result.

Use public fixtures in `benchmarks/` for reproducible measurements. Keep
private firmware, vendor headers, local tool paths and generated listings
out of the repository. Keil checks require a separately licensed installation.
Report which comparisons ran and distinguish simulator results from hardware
measurements.

## Maintain documentation

Keep the README focused on getting started. Put firmware guidance in
`docs/`, implementation and test references in `docs/development/`, and
agent workflow here. Describe current behavior and limits. Leave milestone
history and individual run logs in commit history.
