#!/bin/sh
# Builds enginex-bootvid, a small static single-codec H.264 player (no audio) for EngineX OS.
# Supports both SHM mode (GLES2 YUV texture feed for libengine-ui-hook.so) and optional early-boot
# /dev/fb0 mode (flag-gated, off by default on Gen-1).
#
# Run on the build host:
#   OUT=/abs/enginex-bootvid sh tools/bootvid/build.sh                   # static armhf (Gen-1, Gen-2 armhf)
#   CROSS= OUT=/abs/enginex-bootvid-arm64 sh tools/bootvid/build.sh      # static arm64 (AZ04 on arm64 host)
#
# Reuses the pinned FFmpeg 4.4.3 tarball & SHA-256 cached by tools/aacenc/build.sh and tools/avdec/build.sh
# in $FFMPEG_HEADERS_CACHE (default ~/.cache/enginex-ffmpeg-headers), and caches the minimal H.264-only
# static libraries per target arch in $FFMPEG_BOOTVID_CACHE (default ~/.cache/enginex-bootvid-ffmpeg).
set -eu
cd "$(dirname "$0")"
cross=${CROSS-arm-linux-gnueabihf-}
out=${OUT:?OUT=/absolute/path/of/the/binary}

VER=4.4.3
SHA=6c5b6c195e61534766a0b5fe16acc919170c883362612816d0a1c7f4f947006e

cc="${cross}gcc"
strip_bin="${cross}strip"
readelf_bin="${cross}readelf"
machine=$("$cc" -dumpmachine)
own=
case "$machine" in
    arm*gnueabihf*|arm*linux*)
        ff_arch=arm
        ff_cpu=cortex-a17
        ff_extra_cflags="-O2 -ffunction-sections -fdata-sections -mfpu=neon -mfloat-abi=hard"
        own="-mcpu=cortex-a17 -mfpu=neon -mfloat-abi=hard"
        ;;
    aarch64*)
        ff_arch=aarch64
        ff_cpu=generic
        ff_extra_cflags="-O2 -ffunction-sections -fdata-sections"
        ;;
    *)
        ff_arch=$(uname -m)
        ff_cpu=generic
        ff_extra_cflags="-O2 -ffunction-sections -fdata-sections"
        ;;
esac

hdr_cache=${FFMPEG_HEADERS_CACHE:-$HOME/.cache/enginex-ffmpeg-headers}
lib_cache=${FFMPEG_BOOTVID_CACHE:-$HOME/.cache/enginex-bootvid-ffmpeg}
prefix="$lib_cache/ffmpeg-$VER-h264-speed-$ff_arch"

if [ ! -f "$prefix/lib/libavcodec.a" ] || [ ! -f "$prefix/lib/libavformat.a" ] || [ ! -f "$prefix/lib/libavutil.a" ]; then
    mkdir -p "$hdr_cache" "$lib_cache"
    tarball="$hdr_cache/ffmpeg-$VER.tar.xz"
    if [ ! -s "$tarball" ]; then
        curl -fsSL --retry 3 -o "$tarball.part" "https://ffmpeg.org/releases/ffmpeg-$VER.tar.xz"
        mv "$tarball.part" "$tarball"
    fi
    printf '%s  %s\n' "$SHA" "$tarball" | sha256sum -c --quiet - || {
        rm -f "$tarball"
        echo "checksum mismatch: ffmpeg-$VER.tar.xz" >&2
        exit 1
    }

    tmp=$(mktemp -d "$lib_cache/build-$ff_arch.XXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    tar -xJf "$tarball" -C "$tmp"
    src="$tmp/ffmpeg-$VER"
    bld="$tmp/obj"
    stage="$tmp/install"
    mkdir -p "$bld" "$stage"

    cross_flags=""
    if [ -n "$cross" ]; then
        cross_flags="--enable-cross-compile --cross-prefix=$cross"
    fi

    (
        cd "$bld"
        # Single video codec (H.264), single container family (MP4/MOV + raw Annex-B H.264),
        # file protocol only, zero audio/network/filters/encoders/swscale/zlib. Built for speed (600 KB more than for size): the start film
        # is decoded while Engine loads beside it.
        # shellcheck disable=SC2086
        "$src/configure" \
            --prefix="$stage" \
            --target-os=linux \
            --arch="$ff_arch" \
            --cpu="$ff_cpu" \
            $cross_flags \
            --enable-static \
            --disable-shared \
            --disable-everything \
            --disable-programs \
            --disable-doc \
            --disable-avdevice \
            --disable-avfilter \
            --disable-swresample \
            --disable-swscale \
            --disable-postproc \
            --disable-network \
            --disable-autodetect \
            --disable-iconv \
            --disable-bzlib \
            --disable-lzma \
            --disable-zlib \
            --disable-xlib \
            --disable-vaapi \
            --disable-vdpau \
            --disable-v4l2-m2m \
            --disable-debug \
            --enable-neon \
            --enable-pthreads \
            --enable-protocol=file \
            --enable-demuxer=mov \
            --enable-demuxer=h264 \
            --enable-parser=h264 \
            --enable-decoder=h264 \
            --extra-cflags="$ff_extra_cflags" \
            >/dev/null
        make -j"$(nproc 2>/dev/null || echo 4)" >/dev/null
        make install >/dev/null
    )
    rm -rf "$prefix"
    mv "$stage" "$prefix"
    rm -rf "$tmp"
    trap - EXIT
fi

mkdir -p "$(dirname "$out")"
# shellcheck disable=SC2086
"$cc" $own -O2 -Wall -Wextra -Werror -std=gnu11 \
    -ffunction-sections -fdata-sections \
    -isystem "$prefix/include" \
    -static -Wl,--gc-sections -Wl,-z,max-page-size=4096 \
    -o "$out" enginex-bootvid.c \
    "$prefix/lib/libavformat.a" \
    "$prefix/lib/libavcodec.a" \
    "$prefix/lib/libavutil.a" \
    -lpthread -lm
"$strip_bin" "$out"

if "$readelf_bin" -l "$out" | grep -q INTERP; then
    echo "enginex-bootvid must be statically linked: $out" >&2
    exit 1
fi
