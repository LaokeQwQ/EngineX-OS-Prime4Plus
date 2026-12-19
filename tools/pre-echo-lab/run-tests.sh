#!/bin/sh
# #465 lab: build and run every test in tools/pre-echo-lab/.
#   sh tools/pre-echo-lab/run-tests.sh WORKDIR
# Native -O2, then ASan + UBSan, then the real-time budget. With CROSS=1 it also builds the
# armhf binaries (arm-linux-gnueabihf-gcc -static) and runs them: natively on the aarch64
# build host (32-bit EL0), otherwise through qemu-arm, where the timing test is only built.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=${1:?usage: run-tests.sh WORKDIR}
[ ! -e "$work" ] || { echo "$work exists" >&2; exit 1; }
mkdir -p "$work"
cflags="-std=c11 -Wall -Wextra -Werror"

echo "== native"
gcc $cflags -O2 "$here/test_pre_echo.c" -lm -o "$work/test"
"$work/test"
echo "== ASan + UBSan"
gcc $cflags -O1 -g -fsanitize=address,undefined -fno-sanitize-recover=all \
    "$here/test_pre_echo.c" -lm -o "$work/test-san"
"$work/test-san"
echo "== real-time budget (native)"
gcc $cflags -O2 "$here/test_rt_pre_echo.c" -lm -o "$work/rt"
"$work/rt"

if [ "${CROSS:-0}" = 1 ]; then
  arm="-static -march=armv7-a -mfpu=neon -mfloat-abi=hard"
  echo "== armhf"
  arm-linux-gnueabihf-gcc $cflags -O2 $arm "$here/test_pre_echo.c" -lm -o "$work/test-armhf"
  arm-linux-gnueabihf-gcc $cflags -O2 $arm "$here/test_rt_pre_echo.c" -lm -o "$work/rt-armhf"
  case "$(uname -m)" in
    aarch64|arm*) "$work/test-armhf"; "$work/rt-armhf" ;;
    *) qemu-arm "$work/test-armhf"
       echo "rt-armhf built; its timing means nothing under qemu, run it on the build host" ;;
  esac
fi
echo "all pre-echo-lab tests passed"
