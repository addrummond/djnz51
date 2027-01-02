#!/bin/sh
# Make the same installed extension layout used by the isolated smoke test.
set -eu
cd "$(dirname "$0")"
cargo build --release --locked --target wasm32-wasip2
mkdir -p target/djnz51
cp target/wasm32-wasip2/release/djnz51.wasm target/djnz51/extension.wasm
cp extension.toml ../../LICENSE target/djnz51/
tar -C target -czf target/djnz51-zed.tar.gz \
    djnz51/extension.toml djnz51/extension.wasm djnz51/LICENSE
