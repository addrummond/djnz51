# djnz51 for C

Get live diagnostics, completion, hover, signature help, document symbols
and definitions for the djnz51 8051 C compiler. The server uses djnz51's
own headers, target tables and type checker.

1. Build the separate server from the djnz51 repository with
   `mise exec -- go build -trimpath -o djnz51-lsp ./cmd/djnz51-lsp`.
2. Put it on PATH or set `djnz51.serverPath` to its absolute path in **User**
   settings. Reload the window after changing the path.
3. Open a trusted local folder containing **djnz51.toml** at the top level.

```toml
target = "efm8bb3"
sources = ["main.c"]
includes = ["include"]
defines = ["DEBUG=1"]
```

Only `target` is required. Source and include paths are relative to the
configuration file. Open a C source with `#include <device.h>` and request
completion after `TMR2CN0_`. Check **Output → djnz51** for startup errors.
Disable clangd or Microsoft C/C++ for this workspace if they produce
overlapping diagnostics.

See [editor setup](https://github.com/addrummond/djnz51/blob/feature/djnz51-lsp/docs/editors.md)
for the complete configuration, examples and limitations.
