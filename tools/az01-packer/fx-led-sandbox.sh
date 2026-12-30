#!/bin/bash
# Sandbox only, build host (native armhf): run a board's stock 5.4.0 Engine with the real UI hook and UI pack, and
# record what Engine sends to the board's own control surface. tools/az01-packer/controller-seq-fixture.c stands in
# for the panel's ALSA sequencer port, so Engine loads the stock <board>_Controller_Assignments.qml; the probe QML
# (swapped in for the pack's QmlWarnings.qml, never shipped) drives the deck and presses panel buttons through the
# fixture's loopback port. Output: <dir>/<arm>/trace.log (every MIDI message to and from the panel) and engine.log.
#   bash tools/az01-packer/fx-led-sandbox.sh <new-private-dir> <probe.qml> [arm ...]   (arm names only label runs)
# FXLED_STOCK=1 runs Engine with only the probe in the pack (stock QML); =all also turns every hook feature but ui-packs off;
# FXLED_HOOK_OFF='name ...' turns just those features off with the full pack.
# FXLED_SUITE=<armhf enginex-suite> runs its stream-sync in the sandbox on 127.0.0.1:8080 (log: <arm>/stream-sync.log).
# FXLED_MEDIA=<name> mounts a drive at /media/<name> holding the test tracks as music/stick-a.wav, stick-b.wav and
# "stick #2 ?take 100%.wav" (names /data does not have); the probe line "KEEP PULL-DRIVE|" pulls it (lazy unmount, as an unplugged stick; <arm>/pull.log).
# FXLED_STICK=<dir>: a copy of it is the drive /media/STICK, e.g. the `stick` a stem-fx-sandbox.sh run leaves, with a track that has its Stems.
# FXLED_MUSIC=<dir>: its .wav files are in /data/music too. FXLED_METER='<program> <arguments>' reads every sample the sound card is given
# (S32_LE, all channels) from its standard input; what it prints is <arm>/levels.tsv.
# FXLED_CARD names the null sound card (default the board; PRIME 4 loads tracks only on "PRIME 4 Audio").
# FXLED_BOARD (JP21 default; every board but JP14), FXLED_ROOTFS=<rootfs.ext2> and FXLED_PACKS=<build_packs
# output> reuse earlier extractions, FXLED_HOOK=<libengine-ui-hook.so> the hook (default: the repository's; the 64-bit boards JP24 and RMZ2
# have none there, so theirs is built from the source), FXLED_SECONDS (default 150) caps each Engine run, FXLED_SETTINGS is extra
# settings.conf text, FXLED_OFFONLOAD (1) and FXLED_LOADS (30) fill the probe's @OFFONLOAD@ / @LOADS@, CTLSEQ_* pass
# through to the fixture. Run it under the build host's enginex-run sandbox slot.
# FXLED_STARTS='first:full restart:quick setting:quick kill:full': one unit's life in one sandbox. Engine is started as on a deck, by
# engine-ui-guard (pre, launch, stop, and watch beside it), so a role of the 4-deck layout binds its own button files. A start is the
# first one, a `restart` (as systemctl restart does it), a `setting` (our own restart after a changed setting: the probe lets Engine quit
# with AnalyticsChange) or a `kill` (a power cut). /data stays; /run goes with a power cut only. What stands behind the colon reaches the
# probe as CTLSEQ_PLAN (GET /plan). Output: <arm>/engine-<n>.log, trace-<n>.log, guard.log.
# A probe with @PANEL@ in it gets the controls of the board's own button file there (restart_keys_panel.py).
# FXLED_ENGINE_ARGS goes to Engine in a unit's life. JP14 needs `-skipFirmwareUpdate`: the stand-in cannot say what firmware the platter's motor has.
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
        JP11S) echo gen2 fw-5.4.0-gen2/PRIMEGOPLUS ;;
        NH08S) echo gen2 fw-5.4.0-gen2/MIXSTREAMPROPLUS ;;
        NH10) echo gen2 fw-5.4.0-gen2/MIXSTREAMPROGO ;;
        JP07|JP08|JP11) echo gen1 fw-5.4.0/SC5000 ;;
        JP13|JP14) echo gen1 fw-5.4.0/SC6000 ;;
        JC11|JC16) echo gen1 fw-5.4.0/PRIME4 ;;
        NH08) echo gen1 fw-5.4.0/MIXSTREAMPRO ;;
        JP24) echo az04 fw-5.4.0-gen2/PRIME4G2 ;;
        RMZ2) echo az04 fw-5.4.0-gen2/SYSTEMONE ;;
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
    elif [ "$KIND" != gen1 ]; then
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
    cc=arm-linux-gnueabihf-gcc hook=${FXLED_HOOK:-}
    [ "$KIND" != az04 ] || cc=gcc
    if [ -z "$hook" ] && [ "$KIND" = az04 ]; then
        hook=$W/libengine-ui-hook.so
        (cd "$REPO/tools/ui-mod" && CROSS= OUT="$hook" sh build.sh) > "$W/hook.log" 2>&1
    fi
    [ -z "$hook" ] || [ "$hook" = "$W/libengine-ui-hook.so" ] || cp "$hook" "$W/libengine-ui-hook.so"
    $cc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    $cc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/ctlseq.so" "$REPO/tools/az01-packer/controller-seq-fixture.c" -ldl -lpthread
    # Engine loads tracks only with an audio device: the shadow-twin null card with a monotonic clock.
    $cc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-null.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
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
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
[ "$KIND" = az04 ] || mount -t tmpfs tmpfs "$R/var/volatile"
[ "$KIND" != az04 ] || mount -t tmpfs tmpfs "$R/var"
mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache"
if [ "$KIND" = az04 ]; then
    mkdir -p "$R/var/lib/dbus"
    ln -sf volatile/tmp "$R/var/tmp"; ln -sf volatile/log "$R/var/log"; ln -sf ../run "$R/var/run"
    printf '1234567890abcdef1234567890abcdef\n' > "$R/var/lib/dbus/machine-id"
fi
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" "$R/tmp/home" \
    "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles" "$R/data/AppDataUser/AIR Music Technology/Engine/State"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=$(echo "$BOARD" | tr A-Z a-z)
printf '%s\0' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
case "$KIND" in
    gen1) compat="inmusic,$lower\0rockchip,rk3288" ;;
    gen2) second=az05; [ "$BOARD" = JC11S ] && second=az01; compat="inmusic,$lower\0inmusic,$second\0rockchip,rk3288" ;;
    az04) compat="inmusic,$lower\0rockchip,rk3588" ;;
esac
printf "$compat\0" > "$R/sys/firmware/devicetree/base/compatible"
# The battery models switch themselves off without a mains and battery state (as in ui-monkey.sh).
case "$BOARD" in
    JP11 | JP11S | NH10)
        supply=$R/sys/class/power_supply
        mkdir -p "$supply/az01-ac-power" "$supply/sbs-3-000b"
        echo Mains > "$supply/az01-ac-power/type"; echo 1 > "$supply/az01-ac-power/online"
        echo Battery > "$supply/sbs-3-000b/type"; echo Full > "$supply/sbs-3-000b/status"
        echo 1 > "$supply/sbs-3-000b/present"; echo 100 > "$supply/sbs-3-000b/capacity" ;;
esac
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/$arm/interrupts"
[ "$KIND" != az04 ] || printf ' 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' >> "$W/$arm/interrupts"
mount --bind "$W/$arm/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
for n in 41 42 43; do
    mkdir -p "$R/proc/irq/$n"
    printf 'f\n' > "$R/proc/irq/$n/smp_affinity"
    printf '0-3\n' > "$R/proc/irq/$n/smp_affinity_list"
done
hook=$W/libengine-ui-hook.so
[ -f "$hook" ] || hook=$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so
cp "$hook" "$W/ctlseq.so" "$W/alsa-null.so" "$R/tmp/"
preload=/tmp/alsa-null.so:/tmp/libengine-ui-hook.so:/tmp/ctlseq.so
[ "$KIND" = gen1 ] || { cp "$W/identity.so" "$R/tmp/identity.so"; preload=/tmp/identity.so:$preload; }
# FXLED_STOCK=1: stock QML everywhere: the pack holds only the probe. FXLED_STOCK=all also switches off every hook
# feature but ui-packs (which carries the probe); the sandbox's null sound card then crashes Engine at the first load.
if [ "${FXLED_STOCK:-0}" != 0 ]; then
    mkdir -p "$R/data/enginex/ui/packs/en"
    # FXLED_HOOK_KEEP='name ...': features left on with FXLED_STOCK=all (besides ui-packs).
    [ "$FXLED_STOCK" != all ] || sed -n 's/^ *X([A-Z0-9_]*, "\([a-z0-9-]*\)").*/\1/p' "$REPO/tools/ui-mod/hook_features.h" \
        | grep -vx -e ui-packs $(for k in ${FXLED_HOOK_KEEP:-}; do printf -- '-e %s ' "$k"; done) > "$R/data/enginex/hook-disable.conf"
else
    cp -a "$W/packs/en" "$R/data/enginex/ui/packs/en"
fi
# FXLED_HOOK_OFF='name ...': these hook features off (hook-disable.conf) with the full pack, e.g. dsp-guards for a
# console without the PX selector (#509 part 1 checks the stock FX SELECT path that way).
[ -z "${FXLED_HOOK_OFF:-}" ] || printf '%s\n' ${FXLED_HOOK_OFF} > "$R/data/enginex/hook-disable.conf"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
sed "s/@BOARD@/$BOARD/g; s/@ARM@/$arm/g; s/@OFFONLOAD@/${FXLED_OFFONLOAD:-1}/g; s/@LOADS@/${FXLED_LOADS:-30}/g" "$W/probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
if grep -q '@PANEL@' "$W/probe.qml"; then # the controls of this board's own button file
    modules=$(find "$LAB/5.4.0/qrc/ControlSurfaceModules" -name qmldir -printf '%h\n' | head -n 1)
    python3 "$REPO/tools/az01-packer/restart_keys_panel.py" "$R/usr/Engine/AssignmentFiles/PresetAssignmentFiles/$BOARD/${BOARD}_Controller_Assignments.qml" \
        --modules "$modules" --into "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml" > "$W/$arm/panel.json"
fi
cp "$W/music/"*.wav "$R/data/music/"
[ -z "${FXLED_MUSIC:-}" ] || cp "$FXLED_MUSIC/"*.wav "$R/data/music/"
if [ -n "${FXLED_MEDIA:-}" ]; then
    mount -t tmpfs tmpfs "$R/media"
    mkdir -p "$R/media/$FXLED_MEDIA"
    mount -t tmpfs tmpfs "$R/media/$FXLED_MEDIA"
    mkdir -p "$R/media/$FXLED_MEDIA/music"
    cp "$W/music/fxled-a.wav" "$R/media/$FXLED_MEDIA/music/stick-a.wav"
    cp "$W/music/fxled-b.wav" "$R/media/$FXLED_MEDIA/music/stick-b.wav"
    cp "$W/music/fxled-a.wav" "$R/media/$FXLED_MEDIA/music/stick #2 ?take 100%.wav" # '#', '?' and '%' in a real name
fi
drive=()
if [ -n "${FXLED_STICK:-}" ]; then
    mount -t tmpfs tmpfs "$R/media"
    mkdir -p "$R/media/STICK"
    mount -t tmpfs tmpfs "$R/media/STICK" # A drive is a mount: the hook makes no library for a plain folder under /media.
    cp -a "$FXLED_STICK/." "$R/media/STICK/"
    drive=(-extraDriveDir=/media/STICK)
fi
printf 'lang=en\n%s' "${FXLED_SETTINGS:-}" > "$R/data/enginex/ui/settings.conf"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/$arm/dbus.log" 2>&1 || true
# The panel's answer to Engine's MIDI Identity Request (panel_identity.py): without it Engine loads no controller file.
if [ -z "${CTLSEQ_IDENTITY:-}" ]; then
    CTLSEQ_IDENTITY=$(python3 -I "$REPO/tools/az01-packer/panel_identity.py" "$R" "$BOARD")
    export CTLSEQ_IDENTITY
fi
ctl_env=()
while IFS='=' read -r k v; do ctl_env+=("$k=$v"); done < <(env | grep '^CTLSEQ_' || true)
suite=
if [ -n "${FXLED_SUITE:-}" ]; then
    cp "$FXLED_SUITE" "$R/tmp/enginex-suite"
    chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home /tmp/enginex-suite stream-sync \
        --listen :8080 --disable-guard --embed-prolink=false --state-dir /tmp/home/state > "$W/$arm/stream-sync.log" 2>&1 &
    suite=$!
    for _ in $(seq 100); do (exec 3<>/dev/tcp/127.0.0.1/8080) 2>/dev/null && break; sleep 0.2; done
    [ -z "${FXLED_MEDIA:-}" ] || chroot "$R" /bin/ls -la /media "/media/$FXLED_MEDIA/music" > "$W/$arm/media-check.txt" 2>&1 || true
fi
platform=offscreen
if [ "$BOARD" = RMZ2 ]; then # the screen stands upright
    printf '{"screens":[{"name":"panel","x":0,"y":0,"width":800,"height":1280,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n' > "$R/tmp/screen.json"
    platform=offscreen:configfile=/tmp/screen.json
fi
pcm=()
if [ -n "${FXLED_METER:-}" ]; then
    mkfifo "$R/tmp/pcm"
    ${FXLED_METER} < "$R/tmp/pcm" > "$W/$arm/levels.tsv" &
    pcm=(SBX_PCM=/tmp/pcm)
fi
if [ -n "${FXLED_STARTS:-}" ]; then
    . "$REPO/tools/az01-packer/unit-life.sh.inc"
    [ -z "$suite" ] || { kill "$suite" 2>/dev/null; wait "$suite" 2>/dev/null || true; }
    echo "FXLED $arm: unit life over, $(ls "$W/$arm"/engine-*.log | wc -l) starts"
    exit 0
fi
rc=0
# The probe ends with "<TAG> DONE|": stop Engine then (timeout passes the TERM on) instead of waiting FXLED_SECONDS.
timeout --kill-after=5s "${FXLED_SECONDS:-150}s" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/qt/lib LD_PRELOAD="$preload" QT_QPA_PLATFORM=$platform QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
    SBX_CARD="${FXLED_CARD:-$BOARD}" SBX_OUT="${FXLED_OUT:-8}" SBX_IN="${FXLED_IN:-$([ "$KIND" = az04 ] && echo 6 || echo 2)}" SBX_CLOCK_HZ=48000 \
    QT_LOGGING_RULES="${FXLED_LOGGING_RULES:-}" CTLSEQ_TRACE=/tmp/ctlseq-trace.log "${ctl_env[@]}" "${pcm[@]}" \
    /usr/Engine/Engine -d0 "${drive[@]}" > "$W/$arm/engine.log" 2>&1 &
engine=$!
pulled=
while kill -0 "$engine" 2>/dev/null; do
    if grep -aq '^\[W\] [A-Z]* DONE|' "$W/$arm/engine.log" 2>/dev/null; then sleep 3; kill -TERM "$engine" 2>/dev/null; break; fi
    if [ -n "${FXLED_MEDIA:-}" ] && [ -z "$pulled" ] && grep -aq 'KEEP PULL-DRIVE|' "$W/$arm/engine.log" 2>/dev/null; then
        umount -l "$R/media/$FXLED_MEDIA" && rmdir "$R/media/$FXLED_MEDIA"
        pulled=1
        echo "$(date +%T.%N) pulled /media/$FXLED_MEDIA: $(ls "$R/media" | tr '\n' ' ')" > "$W/$arm/pull.log"
    fi
    sleep 0.5
done
wait "$engine" || rc=$?
[ -z "$suite" ] || { kill "$suite" 2>/dev/null; wait "$suite" 2>/dev/null || true; }
cp "$R/tmp/ctlseq-trace.log" "$W/$arm/trace.log" 2>/dev/null || : > "$W/$arm/trace.log"
cp "$R/tmp/engine-quit-reason" "$W/$arm/quit-reason" 2>/dev/null || true
echo "FXLED $arm: Engine exit $rc, $(grep -c ' OUT ' "$W/$arm/trace.log" || true) panel messages, $(grep -c ' IN ' "$W/$arm/trace.log" || true) presses"
