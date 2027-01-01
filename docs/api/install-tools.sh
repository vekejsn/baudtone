#!/bin/sh
# Install only the documentation tools, scoped to this checkout.
set -eu
if [ "$(uname -s)/$(uname -m)" != Linux/x86_64 ]; then
    echo "For other platforms, install Pandoc, Doxygen and pdoc as described in docs/README.md." >&2
    exit 1
fi

python3 -m venv build/doc-tools
build/doc-tools/bin/python -m pip install pdoc==16.0.0
tmp=$(mktemp -d build/doc-tools/download.XXXXXX)
trap 'rm -rf "$tmp"' EXIT

install_tool() {
    name=$1
    archive="$tmp/$name.tar.gz"
    curl -fsSL --retry 3 "$2" -o "$archive"
    echo "$3  $archive" | sha256sum -c -
    tar -xzf "$archive" -C build/doc-tools/bin --strip-components=2 "$4/bin/$name"
}

install_tool pandoc \
    https://github.com/jgm/pandoc/releases/download/3.14/pandoc-3.14-linux-amd64.tar.gz \
    c5f4720cdefb3f7bdc5d07202ef579feef0d1370773c873804dd8fdaa8c4f1b8 pandoc-3.14
install_tool doxygen \
    https://www.doxygen.nl/files/doxygen-1.13.2.linux.bin.tar.gz \
    f2c0a349403bc5b5ade3f501301e32b49ea31b3182666954bc398452fbc0dd1c doxygen-1.13.2
