#!/bin/sh
# Builds enginex-rmxd cleanly for armhf (Prime 4 / JC11), aarch64 (Prime 4 G2 / AZ04), and host x86_64.
set -eu

DIR=$(cd "$(dirname "$0")" && pwd)
OUT_DIR=${OUT_DIR:-"$DIR/../../docs/mods/src/rmx-lpd8/bin"}
mkdir -p "$OUT_DIR"

CFLAGS="-std=c11 -O2 -Wall -Wextra -Werror"

build_one() {
    cc=$1
    out=$2
    echo "building $out with $cc"
    "$cc" $CFLAGS "$DIR/enginex_rmxd.c" -lm -o "$out"
}

if command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1; then
    build_one arm-linux-gnueabihf-gcc "$OUT_DIR/enginex-rmxd-armhf"
elif command -v zig >/dev/null 2>&1; then
    echo "building $OUT_DIR/enginex-rmxd-armhf with zig cc (static arm-linux-musleabihf)"
    zig cc -target arm-linux-musleabihf -mcpu=cortex_a9 -mfpu=neon -mfloat-abi=hard \
        -static $CFLAGS "$DIR/enginex_rmxd.c" -lm -o "$OUT_DIR/enginex-rmxd-armhf"
    if command -v llvm-strip-19 >/dev/null 2>&1; then
        llvm-strip-19 --strip-all "$OUT_DIR/enginex-rmxd-armhf"
    fi
fi

if command -v aarch64-linux-gnu-gcc >/dev/null 2>&1; then
    build_one aarch64-linux-gnu-gcc "$OUT_DIR/enginex-rmxd-aarch64"
fi

if command -v gcc >/dev/null 2>&1; then
    arch=$(uname -m)
    build_one gcc "$OUT_DIR/enginex-rmxd-$arch"
fi
