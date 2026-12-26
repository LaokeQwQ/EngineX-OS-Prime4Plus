#!/bin/sh
# Builds and runs the harness unit and script tests on a build host (never on the Mac).
#   native:  sh harness/run_harness_tests.sh
#   armhf:   CC=arm-linux-gnueabihf-gcc EXTRA='-mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard' sh harness/run_harness_tests.sh
# The module's own test glob (colorfx/test_cfx_*.c) is not touched: these tests are harness/test_*.c and harness/test_*.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
CC=${CC:-gcc}
OUT=${OUT:-/tmp/cfx-harness-tests-$$}
mkdir -p "$OUT"
export OUT
CFLAGS="-std=c99 -O2 -Wall -Wextra -Werror -pedantic -ffp-contract=off ${EXTRA:-}"
fail=0
OUT="$OUT/bin" sh "$here/build.sh" || fail=1
for t in test_harness test_compare test_bench; do
    [ -f "$here/$t.c" ] || continue
    # shellcheck disable=SC2086
    if ! $CC $CFLAGS "$here/$t.c" -lm -o "$OUT/$t"; then echo "BUILD FAIL $t"; fail=1; continue; fi
    "$OUT/$t" || { echo "RUN FAIL $t"; fail=1; }
done
# The negative tests of the scripts themselves must exist (a missing file would otherwise be skipped silently by the glob below).
for t in test_xarch.sh test_render.sh; do
    [ -f "$here/$t" ] || { echo "MISSING $t"; fail=1; }
done
for t in "$here"/test_*.sh; do
    [ -f "$t" ] || continue
    BIN="$OUT/bin" sh "$t" || { echo "SCRIPT FAIL $(basename "$t")"; fail=1; }
done
rm -rf "$OUT"
[ $fail -eq 0 ] && echo "HARNESS ALL PASS" || echo "HARNESS SOME FAILED"
exit $fail
