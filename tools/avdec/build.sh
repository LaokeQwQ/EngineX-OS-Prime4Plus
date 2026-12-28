#!/bin/sh
# Builds enginex-avdec, the streaming all-format audio decoder front end (it carries no codec: it
# opens the stock libavformat.so.58 / libavcodec.so.58 / libavutil.so.56 / libswresample.so.3 that
# every Engine OS 5.3/5.4 base image ships). Run on the build host:
#   OUT=/abs/enginex-avdec sh tools/avdec/build.sh                       # armhf (Gen-1, Gen-2 armhf)
#   CROSS= OUT=/abs/enginex-avdec-arm64 sh tools/avdec/build.sh          # AZ04 on an arm64 host
# Uses FFmpeg 4.4.3's headers (same pinned tarball and sha256 as tools/aacenc/build.sh) cached in
# $FFMPEG_HEADERS_CACHE (default ~/.cache/enginex-ffmpeg-headers). FFMPEG_HEADERS=<dir> uses an
# unpacked include tree instead (offline builds).
set -eu
cd "$(dirname "$0")"
cross=${CROSS-arm-linux-gnueabihf-}
out=${OUT:?OUT=/absolute/path/of/the/binary}
VER=4.4.3
SHA=6c5b6c195e61534766a0b5fe16acc919170c883362612816d0a1c7f4f947006e
inc=${FFMPEG_HEADERS:-}
if [ -z "$inc" ]; then
    cache=${FFMPEG_HEADERS_CACHE:-$HOME/.cache/enginex-ffmpeg-headers}
    inc=$cache/ffmpeg-$VER-avdec-include
    if [ ! -f "$inc/libavformat/avformat.h" ] || [ ! -f "$inc/libswresample/swresample.h" ]; then
        mkdir -p "$cache"
        tarball=$cache/ffmpeg-$VER.tar.xz
        [ -s "$tarball" ] || { curl -fsSL --retry 3 -o "$tarball.part" "https://ffmpeg.org/releases/ffmpeg-$VER.tar.xz" && mv "$tarball.part" "$tarball"; }
        printf '%s  %s\n' "$SHA" "$tarball" | sha256sum -c --quiet - || { rm -f "$tarball"; echo "checksum mismatch: ffmpeg-$VER.tar.xz" >&2; exit 1; }
        tmp=$(mktemp -d "$cache/unpack-avdec.XXXXXX")
        tar -xJf "$tarball" -C "$tmp" --wildcards \
            "ffmpeg-$VER/libavformat/*.h" \
            "ffmpeg-$VER/libavcodec/*.h" \
            "ffmpeg-$VER/libavutil/*.h" \
            "ffmpeg-$VER/libswresample/*.h"
        printf '%s\n' '#ifndef AVUTIL_AVCONFIG_H' '#define AVUTIL_AVCONFIG_H' '#define AV_HAVE_BIGENDIAN 0' \
            '#define AV_HAVE_FAST_UNALIGNED 1' '#endif' > "$tmp/ffmpeg-$VER/libavutil/avconfig.h"
        rm -rf "$inc"
        mv "$tmp/ffmpeg-$VER" "$inc"
        rmdir "$tmp"
    fi
fi
"${cross}gcc" -O2 -Wall -Wextra -Werror -std=gnu11 -isystem "$inc" -Wl,-z,now -Wl,-z,max-page-size=4096 \
    -o "$out" enginex-avdec.c -ldl
"${cross}strip" "$out"
if "${cross}readelf" -V "$out" | grep -E 'GLIBC_2\.(39\.|[4-9][0-9])'; then
    echo "enginex-avdec needs glibc newer than the target's 2.39" >&2
    exit 1
fi
# The armhf linker may list its own loader as a direct dependency.
# Ignore only that loader; the remaining libraries must match exactly.
needed=$("${cross}readelf" -d "$out" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p' | grep -vxF 'ld-linux-armhf.so.3' | sort | tr '\n' ' ')
case $needed in
    "libc.so.6 "|"libc.so.6 libdl.so.2 ") ;;
    *) echo "enginex-avdec links unexpected libraries: $needed" >&2; exit 1 ;;
esac
