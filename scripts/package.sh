#!/bin/sh
# Run from the repository root. Use a fresh output directory for each release.
set -eu
version=${1:?usage: scripts/package.sh VERSION [OUTPUT_DIR]}
out=${2:-dist}
case "$version" in
    *[!a-zA-Z0-9._-]*) echo "Invalid version: $version" >&2; exit 1 ;;
esac
revision=$(git rev-parse HEAD)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$out"
export CGO_ENABLED=0 COPYFILE_DISABLE=1
source_url=https://github.com/addrummond/djnz51/blob/$revision

package_metadata() {
    cp LICENSE "$1/"
    cp "$(go env GOROOT)/LICENSE" "$1/LICENSE-Go"
    cp internal/listing/websim/LICENSE.tinygo "$1/LICENSE-TinyGo"
    printf '%s %s\n%s\n' "$version" "$2" "$revision" > "$1/VERSION"
}

for platform in linux-amd64 linux-arm64 darwin-arm64 windows-amd64 windows-arm64; do
    name=djnz51-$version-$platform
    dir=$work/$name
    mkdir "$dir"
    exe=djnz51
    case "$platform" in
        windows-*) exe=djnz51.exe ;;
    esac
    if [ -n "${DJNZ51_PACKAGE_CACHE:-}" ]; then
        export GOCACHE="$DJNZ51_PACKAGE_CACHE/$platform"
    fi
    GOOS=${platform%-*} GOARCH=${platform#*-} go build -trimpath \
        -o "$dir/$exe" ./cmd/djnz51
    package_metadata "$dir" "$platform"
    # Pin repository links to this build.
    sed -e "s|](docs/|]($source_url/docs/|g" \
        -e "s|](benchmarks/|]($source_url/benchmarks/|g" \
        -e "s|](\\.github/|]($source_url/.github/|g" README.md > "$dir/README.md"
    case "$platform" in
        windows-*) (cd "$work" && zip -qr - "$name") > "$out/$name.zip" ;;
        *) tar -czf "$out/$name.tar.gz" -C "$work" "$name" ;;
    esac
done

# All hosts load the same WASM modules. Keep the extraction paths stable
# so commands in the simulator guide work across releases.
plugins=djnz51-$version-plugins.zip
dir=$work/plugins
mkdir "$dir"
package_metadata "$dir" plugins
set -- internal/peripheral/sb1.wasm internal/peripheral/bb3.wasm internal/peripheral/testdata/mailbox.wasm
cp "$@" "$dir/"
cat > "$dir/README.txt" <<EOF
djnz51 $version simulator plugins

djnz51 embeds sb1.wasm for EFM8SB1 and bb3.wasm for EFM8BB31F64G.
It selects the matching model automatically. You can simulate these
targets without this archive or the -sim-plugin flag.

To try a standalone plugin, run this from the directory containing plugins/
  djnz51 sim -target efm8sb10f8g -sim-plugin plugins/sb1.wasm firmware.hex

mailbox.wasm is a standalone example for plugin developers. Its Go source is at
$source_url/internal/peripheral/testdata/mailbox/main.go

Using plugins
$source_url/docs/simulator.md#peripheral-plugins

Building and testing the mailbox example
$source_url/docs/development/simulator-plugins.md#implementing-another-device
EOF
(cd "$work" && zip -qr - plugins) > "$out/$plugins"
mkdir "$work/test"
unzip -q "$out/$plugins" -d "$work/test"
for module in "$@"; do
    cmp "$module" "$work/test/plugins/${module##*/}"
done

(
    cd "$out"
    if command -v sha256sum >/dev/null; then
        sha256sum ./*.tar.gz ./*.zip
    else
        shasum -a 256 ./*.tar.gz ./*.zip
    fi > SHA256SUMS
)

# Exercise the installed compiler and simulator outside the checkout on a supported host.
host=djnz51-$version-$(go env GOHOSTOS)-$(go env GOHOSTARCH)
if [ -f "$out/$host.tar.gz" ]; then
    tar -xzf "$out/$host.tar.gz" -C "$work/test"
    cp benchmarks/pixels/main.c benchmarks/pixels/pixels.c benchmarks/pixels/pixels.h "$work/test/"
    cd "$work/test/$host"
    ./djnz51 -target efm8sb10f8g -html -o pixels.hex ../main.c ../pixels.c
    test -s pixels.hex.html
    ./djnz51 sim -target efm8sb10f8g -steps 10000 -top 5 pixels.hex
    ./djnz51 sim -target efm8sb10f8g -sim-plugin ../plugins/sb1.wasm -steps 10000 -top 5 pixels.hex
    ./djnz51 -target efm8bb31f64g -html -sim-plugin ../plugins/bb3.wasm -o bb3.hex ../main.c ../pixels.c
    test -s bb3.hex.html
fi
