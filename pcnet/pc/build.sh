#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# A PCnet PC kliensének fordítása Linuxra, Windowsra és macOS-re (Intel és
# Apple Silicon) a build/ mappába. A Go helye: GO (alapból go). A
# GOTOOLCHAIN=local miatt a Go nem tölt le magának újabb változatot: a
# go.mod szerinti Go (1.22) elég.
#
# Használat: pcnet/pc/build.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
go=${GO:-go}
export GOTOOLCHAIN=local CGO_ENABLED=0
cd "$here"
mkdir -p build
for target in linux/amd64 linux/arm64 windows/amd64 darwin/amd64 darwin/arm64; do
    os=${target%/*}
    arch=${target#*/}
    out=build/pcnet-$os-$arch
    [[ $os == windows ]] && out+=.exe
    GOOS=$os GOARCH=$arch "$go" build -trimpath -ldflags "-s -w" -o "$out" .
    echo "$out"
done
