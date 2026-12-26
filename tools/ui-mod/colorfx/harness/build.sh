#!/bin/sh
# Builds the harness tools into $OUT (default ./build-native). Run on a build host, never on the Mac.
#   native aarch64:  sh harness/build.sh
#   armhf:           CC=arm-linux-gnueabihf-gcc EXTRA='-mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard' OUT=build-armhf sh harness/build.sh
#   one tool:        sh harness/build.sh cfx_render
# Same flags as the module tests; -ffp-contract=off keeps armhf and arm64 renders bit-identical.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
CC=${CC:-gcc}
OUT=${OUT:-$here/build-native}
CFLAGS="-std=c99 -O2 -Wall -Wextra -Werror -pedantic -ffp-contract=off ${EXTRA:-}"
mkdir -p "$OUT"
if [ $# -gt 0 ]; then tools="$*"; else tools="cfx_render cfx_music cfx_compare cfx_bench"; fi
for t in $tools; do
    [ -f "$here/$t.c" ] || continue
    # shellcheck disable=SC2086
    $CC $CFLAGS "$here/$t.c" -lm -o "$OUT/$t"
done
echo "built: $OUT"
