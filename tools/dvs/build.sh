#!/bin/sh
# Builds enginex-dvsd, the standalone GPL-3.0 DVS timecode decoder daemon (#333).
# Kept separate from libengine-ui-hook.so so GPL-3.0 Mixxx/xwax code is never
# compiled into any LICENSE-EXCEPTION hook path.
#
#   OUT=/abs/enginex-dvsd sh tools/dvs/build.sh               # armhf (Gen-1, Gen-2 armhf)
#   CROSS= OUT=/abs/enginex-dvsd-arm64 sh tools/dvs/build.sh  # AZ04 on an arm64 host
set -eu
cd "$(dirname "$0")"
cross=${CROSS-arm-linux-gnueabihf-}
out=${OUT:?OUT=/absolute/path/of/the/binary}
mkdir -p "$(dirname "$out")"

xwax_srcs="../../third_party/xwax/filters.c ../../third_party/xwax/fmatrix.c ../../third_party/xwax/lut.c ../../third_party/xwax/lut_mk2.c ../../third_party/xwax/pitch_kalman.c ../../third_party/xwax/ringbuffer.c ../../third_party/xwax/timecoder.c ../../third_party/xwax/timecoder_mk2.c"

# NDEBUG: xwax checks its lookup tables while building them (one uncached search per entry). For Traktor MK2 that is 6.6 s
# instead of 0.3 s on the build host and over half a minute on a busy deck, longer than the hook waits for the daemon: the
# table was thrown away and started again (#333). The test programs keep the checks.
# The 32-bit decks have a Cortex-A17: it divides by itself (Debian's compiler calls a library routine for every division, and the decoder divides for every sample of the record).
# -ffp-contract=off: no product and sum in one step, so every number stays what it was; test_dvs_same.c compares.
tune=
case $("${cross}gcc" -dumpmachine) in arm*) tune="-march=armv7ve -mfpu=neon-vfpv4 -mfloat-abi=hard -mtune=cortex-a17 -ffp-contract=off" ;; esac
"${cross}gcc" -std=c11 -O2 -DNDEBUG $tune -Wall -Wextra -Werror \
    -I../../third_party/xwax -I. -I../ui-mod \
    -ffunction-sections -fdata-sections -Wl,--gc-sections -Wl,-z,now -Wl,-z,defs -Wl,-z,max-page-size=4096 \
    -o "$out" dvsd.c dvs_decoder.c $xwax_srcs -lm
"${cross}strip" "$out"

size=$(wc -c < "$out")
[ "$size" -le 524288 ] || { echo "enginex-dvsd is $size bytes (> 512 KiB)" >&2; exit 1; }
if "${cross}readelf" -V "$out" | grep -E 'GLIBC_2\.(39\.|[4-9][0-9])'; then
    echo "enginex-dvsd needs glibc newer than target's 2.39" >&2
    exit 1
fi
# The armhf linker may list its own loader as a direct dependency.
# Ignore only that loader; the remaining libraries must match exactly.
needed=$("${cross}readelf" -d "$out" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p' | grep -vxF 'ld-linux-armhf.so.3' | sort | tr '\n' ' ')
case $needed in
    "libc.so.6 libm.so.6 "|"libc.so.6 libgcc_s.so.1 libm.so.6 ") ;;
    *) echo "enginex-dvsd links unexpected libraries: $needed" >&2; exit 1 ;;
esac
