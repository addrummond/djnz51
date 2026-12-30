# Release checklist

For a local check, start with the [portable build](#portable-build) and
[additional tests](#additional-checks). Review the [package contents](#packaging)
before pushing a release tag. An ordinary push builds and tests the
archives without publishing them.

## GitHub Releases

CI builds Linux and Windows archives for x86-64 and ARM64, plus a macOS
ARM64 archive, on every push and pull request. Linux and Windows x86-64
runners extract their packaged executables, compile a temporary copy of
the Pixels benchmark and simulate it outside the checkout.

Run `scripts/package.sh snapshot` from a clean checkout on Linux or macOS
with `tar`, `zip` and `unzip` installed. The script builds five compiler
archives and a platform-independent `djnz51-<version>-plugins.zip`. It
checks the extracted WASM files against the originals. On a supported
host it also runs the packaged simulator with the extracted SB1 plugin
and embeds the BB3 plugin in an offline listing.
The output directory defaults to `dist` and must not already exist.

To publish a reviewed commit, push a version tag on that commit.
For example, after verifying the checkout and choosing an unused version:

```sh
version=v0.1.0
git tag -a "$version" -m "djnz51 $version"
git push origin "refs/tags/$version"
```

Use `vMAJOR.MINOR.PATCH` for a regular release. A suffix such as
`-rc.1` marks a GitHub prerelease. Only a tag push can publish.
The release job waits for all test jobs and packaging, checks the SHA-256
manifest, then uploads all six archives and `SHA256SUMS` with generated
release notes. Check [GitHub Releases](https://github.com/addrummond/djnz51/releases)
for the assets. Each `VERSION` file identifies the version, platform or
`plugins`, and full source revision. macOS builds have no Developer ID signature or
notarization.

## Continuous integration

The [workflow](../../.github/workflows/ci.yml) runs on pushes, pull requests,
manual dispatch and a nightly schedule. The default local suite needs only
Go.

Each Linux job [caches Go modules and build outputs](../../.github/actions/setup-go/action.yml)
by job, runner OS and architecture, Go version and the contents of `go.mod`
and `go.sum`. Windows uses the cache in `actions/setup-go`. The package
job keeps a build cache per target under `DJNZ51_PACKAGE_CACHE` and
recreates the archives on every run. The main job also caches TinyGo
intermediates using the toolchain pins and module files. Cache hits still
run the tests and regenerate the WebAssembly modules for comparison.

CI runs the following checks.

* The main job runs the [Clang comparisons](testing.md#generated-c11-checks) with 1,200
  generated valid/invalid pairs, reports Go statement coverage, verifies
  generated files and runs the offline debugger in Chrome.
* The differential job runs on [Ubuntu with SDCC and s51](testing.md#simulator-verification). It checks
  all 255 documented opcodes over 64 seeds and runs the nine
  [generated program families](testing.md#randomized-correctness-checks)
  for seeds 17 through 24. All 72 programs must agree with the Go model.
  SDCC must also agree on 63. Expression seed 23 and the signed promotion
  family use only the Go model because SDCC 4.6 produces incorrect results.
* The stress job runs 50,000 random floating-point arithmetic cases per
  tested format and checks compiler cache tests with Go's race detector.
* The required [robustness job](testing.md#continuous-compiler-robustness-tests)
  checks 24 fixed linked images plus source, machine, board, diagnostic
  and simulated Pico tests. Scheduled and manual runs check 240 images,
  exhaustive operand pairs for three machine rewrites and six deliberate
  compiler mutations. The default rotating seed is the UTC calendar date
  as YYYYMMDD. Use the logged seed in a manual dispatch to repeat it.
  A failed run retains the `compiler-robustness` artifact for seven days.
  The stress job also checks matrix and layout isolation under the race detector.
* The fuzz job runs each target for 15 seconds, or three minutes nightly.
  Download the `fuzz-reproducers` artifact after a failure and extract it
  under `internal/ir/testdata/fuzz/` to replay with `go test ./internal/ir`.

[Licensed C51 comparisons](testing.md#compare-with-keil) are optional
local checks. The publishing workflow uses the jobs above.

To reproduce the stress and fuzz jobs locally, run

```sh
DJNZ51_FLOAT_STRESS=1 go test -count=1 -timeout 15m -run '^TestFloatArithmetic$' ./internal/mcs51
go test -race -count=1 -run 'Cache|Memo|Incremental' ./internal/mcs51
go test -race -count=1 -run '^TestRobust(Reset|Repeatability|Slots|Matrix|Link)$' ./internal/bench ./internal/mcs51
for target in FuzzParse FuzzParserRecovery FuzzConstantExpression; do
    go test ./internal/ir -run '^$' -fuzz "^${target}$" -fuzztime 15s || break
done
```

## Portable build

Use a clean checkout with Go 1.26.11 or newer. Leave optional test and
tool variables unset. From the repository root, run the following checks.

```sh
go vet ./...
go test -count=1 ./...
go build -trimpath -o djnz51 ./cmd/djnz51
export PATH="$PWD:$PATH"
djnz51 -h
djnz51 bench smoke
djnz51 -target efm8sb10f8g -html -o pixels.hex benchmarks/pixels/main.c benchmarks/pixels/pixels.c
djnz51 sim -target efm8sb10f8g -steps 10000 pixels.hex
```

Check that the image, map, text listing and offline HTML open correctly.
The example exercises cross-file calls. The compiler, embedded headers
and listing renderer should work outside the source tree.

## Additional checks

* [Regenerate peripheral headers](README.md#peripheral-data) and
  [rebuild the WASM modules and test in Chrome](testing.md#rebuilding-the-offline-simulator)
  with the pinned tools. Check `git diff --exit-code -- internal/cpp/include internal/peripheral internal/listing/assets`
  to catch stale headers, register layouts, peripheral plugins or debugger assets.
* With [s51](testing.md#simulator-verification), run
  `go test -tags s51 -count=1 -run TestS51Instructions ./internal/emu`.
* With Clang, run the [C11 checks](testing.md#c11-compatibility).
  With SDCC, run the [differential tests](testing.md#randomized-correctness-checks).
* For an optional size comparison, run `go run ./cmd/djnz51 bench release`
  with all five locally generated reference builds. Without matching
  references, leave comparisons unscored.

## Packaging

Review `git ls-files` and the compiler's embedded assets before publishing.
Extract one binary archive outside the checkout. Check its `VERSION`,
licenses and README links. Source, guide and workflow links should
point at the packaged revision. The [plugin ZIP](../simulator.md#peripheral-plugins)
extracts to `plugins/` with `sb1.wasm`, `bb3.wasm`, `mailbox.wasm`, a short
README, version information and license files.

```sh
go list -f '{{.ImportPath}} {{.EmbedFiles}}' ./internal/cpp ./internal/clang \
  ./internal/listing ./internal/listing/assets ./internal/peripheral
git archive --format=tar.gz --prefix=djnz51/ -o djnz51-source.tar.gz HEAD
tar -tzf djnz51-source.tar.gz
```

Package a reviewed commit. Include the [MIT license](../../LICENSE) with
source and binary distributions. Retain the Go and TinyGo BSD notices in
[the bundled WebAssembly runtime](../../internal/listing/assets/wasm_exec.js).
For binaries, ship the compiler built
with `-trimpath` and identify the host OS, architecture and source revision.
Keep vendor headers, proprietary tools, private application sources, caches,
Wine prefixes and reference artifacts out of packages. HTML listings
embed source text and paths. Inspect reports before sharing them.
