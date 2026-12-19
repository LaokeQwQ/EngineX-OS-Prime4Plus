#!/bin/bash
# Sandbox only, build host (native armhf): run a board's stock 5.4.0 Engine with the real UI hook and UI pack, and
# record what Engine sends to the board's own control surface. tools/az01-packer/controller-seq-fixture.c stands in
# for the panel's ALSA sequencer port, so Engine loads the stock <board>_Controller_Assignments.qml; the probe QML
# (swapped in for the pack's QmlWarnings.qml, never shipped) drives the deck and presses panel buttons through the
# fixture's loopback port. Output: <dir>/<arm>/trace.log (every MIDI message to and from the panel) and engine.log.
#   bash tools/az01-packer/fx-led-sandbox.sh <new-private-dir> <probe.qml> [arm ...]   (arm names only label runs)
# FXLED_BOARD (JP21 default; JP20, JP11, JC11, JC11S, NH08), FXLED_ROOTFS=<rootfs.ext2> and FXLED_PACKS=<build_packs
# output> reuse earlier extractions, FXLED_SECONDS (default 150) caps each Engine run, FXLED_SETTINGS is extra
# settings.conf text, FXLED_OFFONLOAD (1) and FXLED_LOADS (30) fill the probe's @OFFONLOAD@ / @LOADS@, CTLSEQ_* pass
# through to the fixture. Run it under the build host's enginex-run sandbox slot.
. "${ENGINEX_MIGRATION:-$(git rev-parse --show-toplevel)/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
LAB=${ENGINEX_LAB}
BOARD=${FXLED_BOARD:-JP21}
image_of() {
    case "$1" in
        JP21) echo gen2 fw-5.4.0/SCLIVE4 ;;
        JP20) echo gen2 fw-5.4.0/SCLIVE2 ;;
        JC11S) echo gen2 fw-5.4.0-gen2/PRIME4PLUS ;;
        JP11) echo gen1 fw-5.4.0/PRIMEGO ;;
        JC11) echo gen1 fw-5.4.0/PRIME4 ;;
        NH08) echo gen1 fw-5.4.0/MIXSTREAMPRO ;;
        *) echo "unsupported board $1" >&2; return 1 ;;
    esac
}
read -r KIND IMAGE < <(image_of "$BOARD")
if [ "${3:-}" != --inner ]; then
    PROBE=$(realpath "${2:?probe QML required}")
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    mkdir -p "$W"
    if [ -n "${FXLED_ROOTFS:-}" ]; then
        ln -s "$(realpath "$FXLED_ROOTFS")" "$W/rootfs.ext2"
    elif [ "$KIND" = gen2 ]; then
        python3 - "$REPO" "$LAB/$IMAGE-5.4.0-Update.img" "$W/rootfs.ext2" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
payload = b[r['offset']:r['offset']+r['size']]
out.write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
    else
        python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/$IMAGE-5.4.0-Update.img" --output "$W/unpacked" > "$W/unpack.log"
        mv "$W/unpacked/rootfs.ext2" "$W/rootfs.ext2"
        rm -rf "$W/unpacked"
    fi
    if [ -n "${FXLED_PACKS:-}" ]; then
        ln -s "$(realpath "$FXLED_PACKS")" "$W/packs"
    else
        python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"
    fi
    arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/ctlseq.so" "$REPO/tools/az01-packer/controller-seq-fixture.c" -ldl -lpthread
    # Engine loads tracks only with an audio device: the shadow-twin null card with a monotonic clock.
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-null.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    # Two short tracks Engine can load from /data (a sine and a click track, 44.1 kHz stereo).
    python3 - "$W/music" <<'PY'
import math, struct, sys, wave
from pathlib import Path
d = Path(sys.argv[1]); d.mkdir()
for name, f in (("fxled-a", 220.0), ("fxled-b", 330.0)):
    with wave.open(str(d / (name + ".wav")), "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(44100)
        frames = bytearray()
        for i in range(44100 * 20):
            beat = (i % 22050) < 600
            v = int(9000 * math.sin(2 * math.pi * f * i / 44100) + (12000 if beat else 0))
            v = max(-32767, min(32767, v))
            frames += struct.pack("<hh", v, v)
        w.writeframes(bytes(frames))
PY
    cp "$PROBE" "$W/probe.qml"
    arms=("${@:3}")
    [ ${#arms[@]} -gt 0 ] || arms=(run)
    for arm in "${arms[@]}"; do
        unshare -m -n -p -f --kill-child bash "$0" "$W" "$arm" --inner
    done
    exit 0
fi
arm=${2:?arm required}
R=$W/$arm/root
mkdir -p "$R"
mount --make-rprivate /
ip link set lo up
mount -o loop,ro "$W/rootfs.ext2" "$R"
for d in tmp run dev data sys var/volatile; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache"
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" "$R/tmp/home" \
    "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles" "$R/data/AppDataUser/AIR Music Technology/Engine/State"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=$(echo "$BOARD" | tr A-Z a-z)
printf '%s\0' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
case "$KIND" in
    gen1) compat="inmusic,$lower\0rockchip,rk3288" ;;
    gen2) second=az05; [ "$BOARD" = JC11S ] && second=az01; compat="inmusic,$lower\0inmusic,$second\0rockchip,rk3288" ;;
esac
printf "$compat\0" > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/$arm/interrupts"
mount --bind "$W/$arm/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
printf 'f\n' > "$R/proc/irq/41/smp_affinity"
printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"
cp "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$W/ctlseq.so" "$W/alsa-null.so" "$R/tmp/"
preload=/tmp/alsa-null.so:/tmp/libengine-ui-hook.so:/tmp/ctlseq.so
[ "$KIND" = gen2 ] && { cp "$W/identity.so" "$R/tmp/identity.so"; preload=/tmp/identity.so:$preload; }
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/en"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
sed "s/@BOARD@/$BOARD/g; s/@ARM@/$arm/g; s/@OFFONLOAD@/${FXLED_OFFONLOAD:-1}/g; s/@LOADS@/${FXLED_LOADS:-30}/g" "$W/probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
cp "$W/music/"*.wav "$R/data/music/"
printf 'lang=en\n%s' "${FXLED_SETTINGS:-}" > "$R/data/enginex/ui/settings.conf"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/$arm/dbus.log" 2>&1 || true
# The panel answers Engine's MIDI Identity Request with its family code (Engine's KnownDevices.xml names the board's
# "<board> Controller" by it) and the firmware version the image ships, or Engine quits to update the panel firmware.
if [ -z "${CTLSEQ_IDENTITY:-}" ]; then
    case "$BOARD" in JP21) family=12 ;; JP20) family=11 ;; JP11) family=0C ;; *) family= ;; esac
    version=$(python3 -I -c 'import json,sys; print(" ".join("%02X" % int(x) for x in json.load(open(sys.argv[1]))["version"].split(".")))' \
        "$R/usr/Engine/Firmware/$BOARD Controller/firmware.json" 2>/dev/null || true)
    [ -n "$family" ] && [ -n "$version" ] && export CTLSEQ_IDENTITY="F0 7E 00 06 02 00 02 0B $family 00 00 $version 00 F7"
fi
ctl_env=()
while IFS='=' read -r k v; do ctl_env+=("$k=$v"); done < <(env | grep '^CTLSEQ_' || true)
rc=0
# The probe ends with "<TAG> DONE|": stop Engine then (timeout passes the TERM on) instead of waiting FXLED_SECONDS.
timeout --kill-after=5s "${FXLED_SECONDS:-150}s" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/qt/lib LD_PRELOAD="$preload" QT_QPA_PLATFORM=offscreen QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
    SBX_CARD="$BOARD" SBX_OUT="${FXLED_OUT:-8}" SBX_IN=2 SBX_CLOCK_HZ=48000 \
    QT_LOGGING_RULES="${FXLED_LOGGING_RULES:-}" CTLSEQ_TRACE=/tmp/ctlseq-trace.log "${ctl_env[@]}" \
    /usr/Engine/Engine -d0 > "$W/$arm/engine.log" 2>&1 &
engine=$!
while kill -0 "$engine" 2>/dev/null; do
    if grep -aq '^\[W\] [A-Z]* DONE|' "$W/$arm/engine.log" 2>/dev/null; then sleep 3; kill -TERM "$engine" 2>/dev/null; break; fi
    sleep 2
done
wait "$engine" || rc=$?
cp "$R/tmp/ctlseq-trace.log" "$W/$arm/trace.log" 2>/dev/null || : > "$W/$arm/trace.log"
cp "$R/tmp/engine-quit-reason" "$W/$arm/quit-reason" 2>/dev/null || true
echo "FXLED $arm: Engine exit $rc, $(grep -c ' OUT ' "$W/$arm/trace.log" || true) panel messages, $(grep -c ' IN ' "$W/$arm/trace.log" || true) presses"
