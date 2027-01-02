# Language server development

See [editor setup](../editors.md) for the project format and local installation.

## Analysis path

[cmd/djnz51-lsp](../../cmd/djnz51-lsp) implements LSP over framed JSON-RPC
on stdio. Only the event loop writes stdout. It owns document versions,
applies sequential UTF-16 changes and snapshots immutable strings before
dispatch. A 45 ms debounce coalesces edits. There is at most one diagnostics
worker, one interactive worker and a queue of at most 64 outstanding requests.
The workers serialize cache updates, then query immutable results. An edit
cancels obsolete requests and invalidates the diagnostics epoch. Publishing
includes the open document version and clears diagnostics for removed inputs.

- [Project planning](../../cmd/djnz51-lsp/config.go) uses strict TOML, resolves
  paths relative to the nearest configuration and preserves source order.
  The compiler and server use `target.Parse`, `Profile.Defines`,
  `cpp.ParseDefine` and `cpp.Predefines`. Only the server imports the TOML decoder.
- [Unit caching](../../cmd/djnz51-lsp/units.go) keys each translation unit
  by project, source path and configuration text. Dependencies include failed
  include candidates, probes and embedded resources read from disk. Open
  buffers take priority, even before a file exists. Each pass rechecks
  dependency contents and drops unneeded units. A cancelled pass cannot
  install a partial graph. Disk inputs must be regular files up to 32 MiB.
- [Tracked preprocessing](../../internal/cpp/trace.go) records active directives,
  physical lines, presumed locations and spellings. Macro arguments retain
  their spellings. Replacement text maps to the invocation. Map parser
  coordinates to these spellings **before** converting byte offsets to UTF-16.
  A name supplied by `#line` never authorizes a disk read. The same presumed
  coordinates can occur more than once, in which case navigation can be absent.
- [IndexUnit](../../internal/ir/index.go) enters through `readUnit` and the
  normal `checkedModule.checkUnit` declaration and body checks. It collects
  optional bindings and uses, then returns before linkage and lowering.
  `CheckUnitWithPointers` continues through additional compilation phases.
  The server runs no optimizer, linker or firmware writer.
- [Symbols](../../cmd/djnz51-lsp/symbols.go) combine checker bindings with
  parser block extents. A truncated function can discard earlier declarations.
  In this case a second index-only pass closes unmatched delimiters. Only
  errors from the original input are published. An unfinished string or
  macro invocation still leaves the preceding input available for queries.
  The server drops syntax trees and expansion maps after building an index.
- [Queries](../../cmd/djnz51-lsp/query.go) select the relevant translation
  unit, resolve scoped names and follow visible external declarations to
  definitions in that project. Static and source-private bindings stay local.
  Header snapshots use a content-addressed file URI so neither editor needs
  a custom protocol.

The server accepts local file URIs and UTF-16 positions. A named VS Code
`untitled:` buffer with an absolute local path can supply an include before
its first save. Definitions keep the open buffer URI. Editors advertising
dynamic file watching receive registrations for `.c`, `.h` and `djnz51.toml`.
The integrations support trusted local projects. A file opened only in the
read-only embedded header cache is for inspection. Query the declarations in
the caller for its target-specific meaning.

## Go and protocol tests

Use the repository's [tool pins](../../.tool-versions). From the root run

```sh
mise install
mise exec -- go test -count=1 ./cmd/djnz51-lsp ./internal/cpp ./internal/ir ./internal/parse
mise exec -- go test -race -count=1 ./cmd/djnz51-lsp ./internal/cpp ./internal/parse ./internal/ir
mise exec -- go test ./...
mise exec -- go vet ./...
```

`TestExecutable` builds the real server and exercises its pipes with framed
requests, notifications, malformed input, cancellation and shutdown.
`TestCLIParity` builds the compiler and checks the same invalid member access
and guarded predefined macros for two targets. Public fixture checks include
Pixels, Digits, Combined and the UART and recursion examples. These tests
never download or launch editors.

## Real VS Code tests

Run as an unprivileged user with Node.js 24.5 or newer, npm, mise and network
access for the initial downloads. The tested versions are Node 26.10.0,
npm 11.19.1, VS Code 1.151.1, `@vscode/test-electron` 4.0.0,
`vscode-languageclient` 12.0.0 and `@vscode/vsce` 4.1.1. For headless
Ubuntu 26.04 runners the following packages cover the editor tests.

```sh
sudo apt-get install xvfb xauth dbus-x11 libgtk-3-0t64 libasound2t64 libnss3 \
    libxss1 libgbm1 libxkbfile1 libsecret-1-0 libnotify4 libxtst6 \
    libatk-bridge2.0-0t64 libdrm2 libxshmfence1 libx11-xcb1 libxcb-shape0 \
    libxcb-xfixes0
editors/test-vscode.sh
```

The [script](../../editors/test-vscode.sh) builds a temporary server, uses
`npm ci`, packages a VSIX and runs both modes. On Linux without DISPLAY
it runs `xvfb-run -a dbus-run-session -- npm test`. Microsoft's
[official test tooling](https://code.visualstudio.com/api/working-with-extensions/testing-extension)
downloads the pinned editor under `editors/vscode/.vscode-test`. The launcher
passes explicit Extension Development Host flags because the runner's
default flags disable the Chromium sandbox. The host needs permission to
run sandboxed Electron. A startup error about namespaces or the setuid helper
requires an appropriately configured runner.

Each mode checks an unrelated C directory, a configured project and a
multi-root workspace in separate temporary profiles. The multi-root case
opens identical files in sibling and nested folders. It checks the diagnostic
and pointer width in each configured folder, excludes unrelated folders
and edits an unsaved header used by another project.
The development run finds the server on PATH.
The installed run uses the VS Code CLI to install the VSIX and loads a
separate empty test driver. It verifies the installed extension path and
uses the machine setting to select the binary. The
[tests](../../editors/vscode/test/suite.js) use document edits, diagnostic
events and provider commands. They require djnz51 results, including an
embedded cache path, device addresses, different target registers, an
unsaved header update, a named header created and closed without saving,
an include completion containing a space and a watched target switch.
On failure the launcher reports extension host logs before removing the
temporary profiles. Set `VSCODE_VERSION` to check another compatible build.

## Real Zed tests

Tested on Linux with Zed 1.33.0, Rust 1.98.1, `zed_extension_api` 0.7.0
and wasm-tools 1.264.0. Use Python 3.12 or newer. Install Xvfb, D-Bus
and the libraries above, plus `xdotool libvulkan1 mesa-vulkan-drivers`
for input and software Vulkan. Set `ZED` to the absolute path of the
Zed launcher. Run on a dedicated virtual display.

```sh
rustup target add wasm32-wasip2
(cd editors/zed && cargo fmt --check)
editors/zed/package.sh
wasm-tools validate editors/zed/target/djnz51/extension.wasm
mise exec -- go build -trimpath -o djnz51-lsp ./cmd/djnz51-lsp
xvfb-run -a dbus-run-session -- python3 editors/zed/smoke.py "$ZED" "$PWD/djnz51-lsp"
```

Packaging uses `cargo build --release --locked --target wasm32-wasip2`.
Zed expects a Wasm component. The [smoke test](../../editors/zed/smoke.py)
unpacks the actual bundle into a disposable data directory and runs
the editor with separate XDG directories. Only this profile trusts its
fixture automatically. The test opts the project in, opens both files and
uses xdotool to edit them. A stdio relay forwards real messages and records
fixture events. It waits for opening, an error and a watched target switch.
Pressing [F12](https://github.com/zed-industries/zed/blob/v1.33.0/assets/keymaps/default-linux.json)
on a macro must produce the correct definition location and open the header
tab. A header edit must change the caller's diagnostic, and an unsaved source
edit must clear it. The test also checks the on-disk files. Both PATH and
`DJNZ51_LSP` are exercised. The full provider assertions run in VS Code and
the Go tests.

## Latency, memory and compiler comparisons

On Linux, build the server and measure the two public projects with

```sh
mise exec -- go build -trimpath -o djnz51-lsp ./cmd/djnz51-lsp
python3 benchmarks/lsp/measure.py ./djnz51-lsp --cold 40 --samples 250
```

The [client](../../benchmarks/lsp/measure.py) copies fixtures into temporary
projects. It measures new processes with a warm OS file cache, including
initialization and first diagnostics. It then alternates inserting a semantic
error and undoing it, matching URI and version on each notification. Both
edit timings include the debounce. It requests hover and completion on a
known use after each fix, checks the result and samples RSS via `/proc`.
Reported times include JSON encoding and transport. Editor rendering adds
other costs. Keep measurements separate from the heavier test suites.

For CPU and allocation profiles run

```sh
work=$(mktemp -d)
mise exec -- go test -run '^$' -bench EditDigits -benchmem -benchtime 5s \
    -cpuprofile "$work/cpu" -memprofile "$work/heap" -o "$work/lsp.test" ./cmd/djnz51-lsp
mise exec -- go tool pprof -top "$work/lsp.test" "$work/cpu"
mise exec -- go tool pprof -top "$work/lsp.test" "$work/heap"
```

Build `./cmd/djnz51` at the two revisions with the same Go toolchain and
`-trimpath`. Supply the two executable paths to

```sh
python3 benchmarks/lsp/compare.py "$BASELINE" "$CANDIDATE" --samples 48
mise exec -- go test -run '^$' -bench 'FrontendStrings|SharedHeaders|ExpandBlocks' \
    -benchmem -count 12 ./internal/cpp ./internal/ir
```

The [comparison](../../benchmarks/lsp/compare.py) disables the build cache,
fixes `SOURCE_DATE_EPOCH=0` and `GOMAXPROCS=4`, warms each executable once,
then alternates order. It checks HEX, listing and map hashes on every build
and reports wall-time medians and a paired median change with a binomial
confidence interval. A separate POSIX alarm bounds each compiler run, so
the timer measures a blocking wait for process exit.
Run the Go benchmarks at both revisions for a closer look at ordinary
frontend cost. These are host measurements.
