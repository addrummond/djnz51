# djnz51 in VS Code and Zed

The optional `djnz51-lsp` server uses the compiler's preprocessor, parser,
type checker, embedded headers and device tables. Edit a source or a header
to see diagnostics before saving. You can also jump to definitions, inspect
types and registers, complete names, get parameter hints and browse document
symbols. The extensions run a local server over standard input and output.

## Install the server

From the repository root, build with the Go version in
[.tool-versions](../.tool-versions).

```sh
mise install
mkdir -p "$HOME/.local/bin"
mise exec -- go build -trimpath -o "$HOME/.local/bin/djnz51-lsp" ./cmd/djnz51-lsp
export PATH="$HOME/.local/bin:$PATH"
```

Use a directory on your editor's PATH or the editor-specific override below.
Use the same revision for the server and the compiler so their headers and
device tables agree. You can build and install both extensions locally
without a marketplace account.

## Open a project

Put a file named `djnz51.toml` at the top of the folder you open. For example,
to explore [Pixels](../benchmarks/pixels), copy that directory to a scratch
folder, put this configuration beside `main.c`, and open the scratch folder.

```toml
target = "efm8sb1"
sources = ["main.c", "pixels.c"]
```

Try Go to Definition on `shift_right` in `main.c`, hover over `command` or
open `pixels.h` and change the name of `PIXEL_SHIFT_MASK`. The callers should
report an error. Undo the edit to clear it.

For a project with separate source and include directories you could use

```toml
target = "efm8bb3"
source_globs = ["src/**/*.c"]
includes = ["include", "board"]
defines = ["DEBUG", "CLOCK_HZ=24500000UL"]
stdout = "semihosting"
```

The same frontend settings on the compiler command line are

```sh
djnz51 -target efm8bb3 -Iinclude -Iboard -DDEBUG -DCLOCK_HZ=24500000UL \
    -semihosting -o app.hex src/main.c src/display.c
```

The configuration only controls analysis. The server never runs project
commands. The compiler continues to take its options on the command line.

| Key | Meaning |
| --- | --- |
| `target` | Required in a configuration file. Use a part or alias from `djnz51 -list-targets`. |
| `sources` | Explicit C files in source order. Open C files are always analyzed. |
| `source_globs` | Project-relative patterns for C files. Use `src/*.c` for one directory or `src/**/*.c` for that directory and all its subdirectories. |
| `includes` | Ordered `-I` directories. Quoted includes search the source directory first. Compiler headers are the fallback. |
| `defines` | Ordered `-D` strings, either `NAME` (value 1) or `NAME=value`. |
| `max-threads` | Set to 2 through 16 for [threads](threads.md). Zero or absent disables threads. |
| `recursion-stack` | XDATA bytes per recursive context. Defaults to zero. |
| `stdout` | Omit for normal firmware output or select `"semihosting"` on EFM8 or `"c2d"` on SB1. |

You can combine both lists. Explicit files come first, followed by each
pattern's matches in alphabetical order. The first occurrence of a file
wins. Use forward slashes in patterns. Unmatched patterns add no files.
The server checks for new and deleted files on each analysis pass.

### Configuration discovery

The server searches from the file's directory up to the workspace root.
The nearest directory with a configuration wins. Within that directory,
the server uses the first file it finds in this order.

1. `.djnz51.local.toml` for a local override.
2. `.git/djnz51.toml` for a private configuration outside the tracked files.
3. `djnz51.toml` for a shared configuration.
4. `.djnz51.toml` for a hidden shared configuration.

Each file is a complete configuration. Options do not merge. An error in
the selected file produces a diagnostic on that file. Git can track dotfiles,
including `.djnz51.local.toml`. To avoid changing ignore rules, use
`.git/djnz51.toml` at the repository root. In a linked worktree, run
`git rev-parse --git-path djnz51.toml` to find its private location.

Paths and globs are relative to the project directory, including when
the file lives in Git metadata. In a worktree this means the directory
containing the `.git` entry. Open the folder containing the project
configuration in your editor and reload after adding the first configuration.

An included header uses its caller's
context, preferring its own project and then source order. Listing all C files
makes that context available before you open a caller. A header with no known
caller is checked on its own. A standalone LSP client can open loose files,
which default to `efm8bb3`. Both supplied integrations require a project.

To try [Digits](../benchmarks/threads/digits.c), copy the `threads` and
`common` directories together. Put the following in their parent directory.

```toml
target = "efm8bb3"
max-threads = 2
sources = ["threads/digits.c"]
```

## VS Code

Use Node.js 24.5 or newer and npm to build the extension. Run from the
repository root.

```sh
cd editors/vscode
npm ci --ignore-scripts
npm run package
code --install-extension ./djnz51-0.1.2.vsix
```

You can also choose **Extensions → Install from VSIX**. Open the trusted
local project folder and reload the window. Configured folders in the same
window share a server so an unsaved header can update callers in another
folder. Each project keeps its own target and include paths. Ordinary C
folders do not activate the extension.
A new C file or header with an assigned local path participates in analysis
before its first save. Anonymous untitled buffers lack a project path.

If the editor cannot find the server, set `djnz51.serverPath` to the absolute
executable path in **User** settings and reload. Check **Output → djnz51**.
To avoid two C providers reporting different results, use **Disable
(Workspace)** on clangd or Microsoft C/C++ for this workspace.

## Zed

Use Zed 1.33 or newer and install Rust through rustup. From the repository
root, build the local [Wasm extension](https://zed.dev/docs/extensions/developing-extensions).

```sh
rustup target add wasm32-wasip2
editors/zed/package.sh
```

In Zed run **zed: install dev extension** and select `editors/zed`. Zed
builds the extension from source. For a prebuilt Linux installation, quit Zed
and unpack the generated archive into a fresh extension directory instead.
The following command skips extraction if an installation already exists.

```sh
dest="${XDG_DATA_HOME:-$HOME/.local/share}/zed/extensions/installed"
mkdir -p "$dest"
test ! -e "$dest/djnz51" && test ! -L "$dest/djnz51" && \
    tar -xzf editors/zed/target/djnz51-zed.tar.gz -C "$dest"
```

Opt in for this project in **.zed/settings.json**. Merge these entries
with any existing project settings. Zed normally treats `.h` as C++. This
[project association](https://zed.dev/docs/configuring-languages) opens
headers as C. Selecting just djnz51 for C avoids duplicate clangd diagnostics.

```json
{
  "file_types": { "C": ["*.h"] },
  "languages": { "C": { "language_servers": ["djnz51"] } }
}
```

Open and trust the project folder. If needed, set `DJNZ51_LSP` in your
shell environment to the absolute server path and restart Zed. Check
**zed: open log** and **dev: open language server logs** for startup errors.
The extension checks for a project configuration or a linked worktree.

## What to expect

- Include `<device.h>` to bring the selected device's registers into scope.
  In a function try completion after `TMR2CN0_`. On BB3 and SB1 hover on
  `TMR2CN0` for SFR address `0xC8`, or on `TMR2CN0_TR2` for bit 2 and
  mask `0x04`. Save the TOML file after switching targets.
- Start typing an include filename to see project and embedded headers.
  Suggestions respect the selected device family and thread settings.
  Project headers can override the bundled versions.
- Go to Definition on `printf` with `<stdio.h>` included opens a read-only
  snapshot under `djnz51-lsp/headers` in the user cache. The version is a
  digest of the header contents. In VS Code you can continue from `printf`
  to `vprintf` in `djnz51/format.h`. The server uses an active caller when
  available. With no caller it uses the first workspace root's settings.
  You can delete this cache with the editors closed. The server recreates
  files as needed.
- In a single-line macro body, Go to Definition can follow direct calls to
  functions visible at the macro definition. On an inactive line the server
  tries the enclosing branch in a temporary copy of the translation unit.
  This leaves diagnostics and build settings unchanged. Other conditionals
  still use the configured macros, so some definitions may be unavailable.
- If a definition is missing, check that the declaration is in scope,
  the implementing file is listed, and the include paths match the build.
  Save configuration and external dependency changes. For changes outside
  the watched workspace, saving an open source forces a fresh disk check.
- During an incomplete edit, queries can return partial results. The server
  avoids guessing when source locations or definitions are ambiguous.
  Whole-program linkage, allocation and optimization diagnostics still
  require a compiler build. There is no rename, find-all-references or
  formatting provider.

See [development and test instructions](development/lsp.md) for the
headless client and real editor suites.
