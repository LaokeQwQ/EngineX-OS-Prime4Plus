#!/bin/sh
# Fake ConfigFS/UDC trees only. Never mount or load host modules.
set -eu
script=$(cd "$(dirname "$0")"/.. && pwd)/rootfs-overlay/usr/sbin/enginex-usb-audio
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
for cmd in mount modprobe; do
    printf '#!/bin/sh\nexit 1\n' > "$tmp/bin/$cmd"
    chmod +x "$tmp/bin/$cmd"
done
export PATH="$tmp/bin:/usr/bin:/bin"
export ENGINEX_CONFIGFS="$tmp/configfs" ENGINEX_UDC_CLASS="$tmp/udc"
rc=0
fail() { echo "FAIL: $*" >&2; rc=1; }
enable() { sh "$script" enable-uac2 "$@" > "$tmp/out" 2>&1; }
mkdir -p "$ENGINEX_UDC_CLASS/mock-usb"
enable 44100 && fail 'claimed success without ConfigFS'
export ENGINEX_CONFIGFS="$tmp/attached"
g="$ENGINEX_CONFIGFS/usb_gadget/enginex_uac2"
f="$g/functions/uac2.usb0"
mkdir -p "$ENGINEX_CONFIGFS/usb_gadget"
rmdir "$ENGINEX_UDC_CLASS/mock-usb"
enable 44100 && fail 'claimed success with no controller'
mkdir "$ENGINEX_UDC_CLASS/mock-usb"
for rate in 44100 96000 48000 48000; do
    enable "$rate" || fail "valid setup: $(cat "$tmp/out")"
    [ "$(cat "$g/UDC")" = mock-usb ] || fail 'wrong controller'
    for dir in c p; do
        [ "$(cat "$f/${dir}_srate" 2>/dev/null)" = "$rate" ] || fail "$dir rate was not $rate"
    done
done
rm -f "$g/UDC"
ln -s /dev/null "$g/UDC"
enable 48000 && fail 'claimed success with empty controller readback'
rm "$g/UDC"
mkdir "$g/UDC"
enable 48000 && fail 'claimed success on failed controller write'
exit "$rc"
