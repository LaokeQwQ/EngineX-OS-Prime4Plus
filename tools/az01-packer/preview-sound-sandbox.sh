#!/bin/bash
# Sandbox only, build host, never ships. "Tap to sound": how long a tap on a track in the list takes to its first sample at the sound card,
# in the real 5.4.0 Engine with this checkout's pack and stream-sync, from a stick of 3 MB/s (a USB stick a deck is loading from).
# Before, the screen stood still while an MP3 was read to its end, and a second tap made meanwhile cancelled the preview: nothing was heard.
#   bash tools/az01-packer/preview-sound-sandbox.sh <work-dir> <board> ...      (root, under the host's enginex-run sandbox slot)
# It is tidal-stems-sandbox.sh with another stick and another driver: boards, output, TIDAL_PREPARE / TIDAL_HOLD / TIDAL_REPO are described
# there. PREVIEW_CASES picks cases of preview-sound-driver.py (its limits are there), PREVIEW_BPS the stick's speed in bytes per second.
# About 100 s for a board once the work directory is prepared. Exit 1 when a limit is broken.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
. "${ENGINEX_MIGRATION:-$HERE/../../rootfs-overlay/usr/libexec/enginex-migration}"
W=$(realpath -m "${1:?work directory required}")
if [ ! -f "$W/stick.ok" ]; then
    mkdir -p "$W/mnt"
    rm -rf --one-file-system "$W/stick"
    # The Demo library of a stock rootfs gives the schema and an analysed track's performance data.
    demo=$(find "${ENGINEX_LAB:-$legacy_lab}" -path '*/Content/DemoDevice/Engine Library/Database2/m.db' -size +50k 2>/dev/null | head -n 1)
    python3 -I "$HERE/preview-sound-stick.py" "${demo:?no Demo library in the lab}" "$W/stick"
    rm -f "$W/stick.img"
    truncate -s 700M "$W/stick.img"
    mkfs.vfat -F 32 -n STICK "$W/stick.img" > /dev/null # Engine does not open an ext4 drive
    mount -o loop "$W/stick.img" "$W/mnt"
    cp -r "$W/stick/." "$W/mnt/"
    umount "$W/mnt"
    : > "$W/stick.ok"
fi
# Nothing is painted: the software renderer holds the screen thread for up to a second at a time, a deck's GPU does not.
export SBX_NO_DRAW=1 SBX_TRACE=/tmp/play.bin TIDAL_STICK=$W/stick.img TIDAL_STICK_BPS=${PREVIEW_BPS:-3000000} TIDAL_DRIVER=$HERE/preview-sound-driver.py
export TIDAL_CASES=${PREVIEW_CASES:-} TIDAL_SECONDS=${TIDAL_SECONDS:-400}
exec bash "$HERE/tidal-stems-sandbox.sh" "$@"
