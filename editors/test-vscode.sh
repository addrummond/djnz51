#!/bin/sh
# Build and test the development extension and the installed VSIX. Both use
# fresh user data, extension directories and workspaces. Run unprivileged.
set -eu

cd "$(dirname "$0")/.."
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
mise exec -- go build -trimpath -o "$bin/djnz51-lsp" ./cmd/djnz51-lsp
original_path=$PATH
export PATH="$bin:$PATH"
cd editors/vscode
npm ci --ignore-scripts --no-fund --no-audit
npm run package

run_suite() {
    if [ "$(uname -s)" = Linux ] && [ -z "${DISPLAY:-}" ]; then
        xvfb-run -a dbus-run-session -- npm test
    else
        npm test
    fi
}

unset VSIX
run_suite
VSIX="$PWD/$(node -p 'const p = require("./package.json"); p.name + "-" + p.version + ".vsix"')"
export VSIX
export PATH="$original_path" TEST_SERVER_PATH="$bin/djnz51-lsp"
test -s "$VSIX"
run_suite
