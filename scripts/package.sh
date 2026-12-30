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
    cp LICENSE "$dir/"
    # Only LICENSE ships alongside the README. Pin repository links to this build.
    source_url=https://github.com/addrummond/djnz51/blob/$revision
    sed -e "s|](docs/|]($source_url/docs/|g" \
        -e "s|](benchmarks/|]($source_url/benchmarks/|g" \
        -e "s|](\\.github/|]($source_url/.github/|g" README.md > "$dir/README.md"
    cp "$(go env GOROOT)/LICENSE" "$dir/LICENSE-Go"
    cp internal/listing/websim/LICENSE.tinygo "$dir/LICENSE-TinyGo"
    printf '%s %s\n%s\n' "$version" "$platform" "$revision" > "$dir/VERSION"
    case "$platform" in
        windows-*) (cd "$work" && zip -qr - "$name") > "$out/$name.zip" ;;
        *) tar -czf "$out/$name.tar.gz" -C "$work" "$name" ;;
    esac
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
    mkdir "$work/test"
    tar -xzf "$out/$host.tar.gz" -C "$work/test"
    cp benchmarks/pixels/main.c benchmarks/pixels/pixels.c benchmarks/pixels/pixels.h "$work/test/"
    cd "$work/test/$host"
    ./djnz51 -target efm8sb10f8g -html -o pixels.hex ../main.c ../pixels.c
    test -s pixels.hex.html
    ./djnz51 sim -target efm8sb10f8g -steps 10000 -top 5 pixels.hex
fi
