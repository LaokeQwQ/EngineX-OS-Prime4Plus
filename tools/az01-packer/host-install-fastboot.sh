#!/bin/sh
# Flash a modified /data image to a second-generation deck in fastboot mode (#61, #88).
# Decks name the partition "data" or "userdata"; ask which one has a size.
set -eu

IMAGE="${1:-userdata.img}"

if [ ! -f "$IMAGE" ]; then
    echo "Usage: $0 <userdata.img>" >&2
    exit 1
fi

if ! command -v fastboot >/dev/null 2>&1; then
    echo "Error: fastboot command not found in PATH" >&2
    exit 1
fi

echo "Connecting to the device in fastboot mode..."
fastboot devices

PART=
# "data" only when it has a non-zero size, as enginex-installer decides it (dataPartition).
# BH2-A7-12: a bootloader without a "data" partition may answer 0; also handle zero-padded or
# unprefixed hex values without triggering POSIX octal parsing or truncating at hex digits.
raw_size=$(fastboot getvar partition-size:data 2>&1 | tr -d '\r' |
    sed -nE 's/.*partition-size:data:[[:space:]]*((0[xX])?[0-9a-fA-F]+)[[:space:]]*$/\1/p' | head -n 1 || true)
case $raw_size in
    0x*|0X*) hex_size=${raw_size#??} ;;
    *) hex_size=$raw_size ;;
esac
if [ -n "$hex_size" ] && [ -n "$(printf '%s' "$hex_size" | tr -d '0')" ]; then
    PART=data
else
    product=$(fastboot getvar product 2>&1 | tr -d '\r' |
        sed -nE 's/.*product:[[:space:]]*([^[:space:]]+).*/\1/p' | head -n 1 | tr '[:upper:]' '[:lower:]' || true)
    case $product in
        *jc11s*|*prime4plus*|*prime4+*)
            echo "Error: PRIME 4+ (JC11S) requires a verified 'data' partition; refusing to fall back to 'userdata'" >&2
            exit 1
            ;;
    esac
    PART=userdata
fi

echo "Flashing the $PART partition with $IMAGE (sending over USB may take several minutes, do not disconnect)..."
fastboot flash "$PART" "$IMAGE"

echo "Rebooting device..."
fastboot reboot

echo "Done! The device will boot stock Engine, trigger the ALSA one-shot boot hook, and restart Engine with EngineX OS."
