#!/bin/bash
# The repository from this script's own path: remote-build copies have no .git.
. "${ENGINEX_MIGRATION:-$(cd "$(dirname "$0")/../.." && pwd)/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
# All-in-one jog scratch on decks 1 and 2: the board's own stock Engine 5.4.0 with the UI hook and the UI pack, natively on
# the build host (no qemu, host services or deck connections). jog-scratch-probe.qml loads a track on each deck, builds
# the board's stock JogWheel and Wheel/Vinyl modules (cut out of its assignment file) with the pack's GlobalAssignmentConfig,
# and drives each deck's jog touch and turn: paused scratch forward and back, a hand on a playing deck, the release.
#   bash tools/az01-packer/jog-scratch-sandbox.sh <new-private-dir> [BOARD ...]      (default: NH08)
#   JOG_HOOK=<libengine-ui-hook.so>  the hook to run (default: the repository's)
#   JOG_BUILDER=<build_packs.py>     the pack builder (another revision's tools/ui-mod/build_packs.py; default: ours)
#   JOG_SETTINGS='k=v k=v'           extra settings.conf lines (for example dvs_deck1=auto)
#   JOG_ARM=<label>                  the arm's name in the log lines (default: default)
#   JOG_SUITE=<armhf enginex-suite>  run that stream-sync next to Engine (the pack then reads the real settings, and
#   JOG_DVSD=<armhf enginex-dvsd>    with JOG_DVSD stream-sync supervises enginex-dvsd for the DVS decks, #333)
#   JOG_PROBE=<probe.qml>            another probe in the same sandbox (meter-led-probe.qml: the panel's level meter LEDs;
#                                    jog-midi-probe.qml: the jog through the panel's own MIDI, JOG_PROBE_VARS="MODE=soak SEED=3 STEPS=60")
#   JOG_PROBE_VARS='K=V ...'         fills @K@ in the probe
#   JOG_CTLSEQ_SRC=<controller-seq-fixture.c>  the panel's ALSA sequencer stand-in (lane 5404-sclive4-leds): Engine then loads
#                                    the board's controller assignment, every panel MIDI message goes to <dir>/<board>-trace.log
#                                    (CTLSEQ_* pass through, for example CTLSEQ_IDENTITY)
#   JOG_CAPTURE=1                    a live capture stream (silence, as an all-in-one's input with nothing plugged in) through
#                                    the DVS sandbox's ALSA fixture, so the hook's DVS tap and enginex-dvsd run as on a deck
# Run it under `enginex-run sandbox` (functional, no timing). It passes on "JOGSBX DONE|PASS|<board>-<arm>|".
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?private sandbox directory required}")
LAB=${ENGINEX_LAB}
ARM=${JOG_ARM:-default}
image_of() {
    case "$1" in
        # One stock rootfs for the PRIME 4 group: the MIXSTREAM PRO image lists JC11, JC16 and NH08 (the board is the product code).
        NH08|JC11|JC16) echo fw-5.4.0/MIXSTREAMPRO ;;
        JP11) echo fw-5.4.0/PRIMEGO ;;
        *) echo "not a first-generation all-in-one: $1" >&2; return 1 ;;
    esac
}
if [ "${2:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    boards=("${@:2}"); [ ${#boards[@]} -gt 0 ] || boards=(NH08)
    for board in "${boards[@]}"; do image_of "$board" > /dev/null; done
    mkdir -p "$W"
    for board in "${boards[@]}"; do
        image=$(image_of "$board")
        dir=$W/$(basename "$image")
        [ -e "$dir" ] || python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/$image-5.4.0-Update.img" --output "$dir" > "$dir.log"
    done
    python3 "${JOG_BUILDER:-$REPO/tools/ui-mod/build_packs.py}" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"
    # Engine only loads and plays tracks with an audio card: the shadow-twin's sandbox-only ALSA null card on a monotonic clock.
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-null-fixture.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    if [ -n "${JOG_CTLSEQ_SRC:-}" ]; then
        arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/ctlseq.so" "$JOG_CTLSEQ_SRC" -ldl -lpthread
    fi
    cp "${JOG_PROBE:-$REPO/tools/az01-packer/jog-scratch-probe.qml}" "$W/probe.qml"
    if [ "${JOG_CAPTURE:-0}" = 1 ]; then
        arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/capture-fixture.so" "$REPO/tools/az01-packer/dvs-sandbox-fixture.c" -ldl -lm
    fi
    # Two non-copyright 60 s test tracks (a 128 BPM kick, a 100 BPM click), so each deck's position moves at every sample.
    python3 -I - "$W/jog-1.wav" "$W/jog-2.wav" <<'PY'
import array, math, sys, wave
for path, bpm, f0 in ((sys.argv[1], 128.0, 55), (sys.argv[2], 100.0, 220)):
    rate, seconds = 44100, 60
    buf = array.array('h', bytes(rate * seconds * 2 * 2))
    beat = 0
    while True:
        start = int(round((0.30 + beat * 60.0 / bpm) * rate))
        if start + rate // 4 >= rate * seconds: break
        for n in range(rate // 5):
            v = int(24000 * math.exp(-n / 2200.0) * math.sin(2 * math.pi * (f0 + 90 * math.exp(-n / 600.0)) * n / rate))
            buf[(start + n) * 2] += v; buf[(start + n) * 2 + 1] += v
        beat += 1
    with wave.open(path, 'wb') as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(rate); w.writeframes(buf.tobytes())
PY
    hook=${JOG_HOOK:-$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so}
    cp "$hook" "$W/libengine-ui-hook.so"
    if [ -n "${JOG_SUITE:-}" ]; then cp "$JOG_SUITE" "$W/suite"; fi
    if [ -n "${JOG_DVSD:-}" ]; then cp "$JOG_DVSD" "$W/enginex-dvsd"; fi
    sha256sum "$W/libengine-ui-hook.so" | sed 's/^/hook sha256 /'
    fail=0
    # The child checks that it really runs in its own mount and network namespaces before its first mount.
    export ENGINEX_OUTER_MNTNS ENGINEX_OUTER_NETNS
    ENGINEX_OUTER_MNTNS=$(readlink /proc/self/ns/mnt)
    ENGINEX_OUTER_NETNS=$(readlink /proc/self/ns/net)
    for board in "${boards[@]}"; do
        unshare -m -n -p -f --kill-child --propagation private bash "$0" "$W" --inner "$board" || fail=1
    done
    [ "$fail" = 0 ] && echo "JOG_SCRATCH RESULT|PASS|$ARM|${boards[*]}" || echo "JOG_SCRATCH RESULT|FAIL|$ARM"
    exit $fail
fi
# --inner is this script's own re-exec. Passed by hand it would skip the unshare above, and the mounts below would land
# in the caller's namespaces (the build host's): refuse unless both namespaces really changed.
if [ -z "${ENGINEX_OUTER_MNTNS:-}" ] || [ -z "${ENGINEX_OUTER_NETNS:-}" ] ||
    [ "$(readlink /proc/self/ns/mnt)" = "$ENGINEX_OUTER_MNTNS" ] || [ "$(readlink /proc/self/ns/net)" = "$ENGINEX_OUTER_NETNS" ]; then
    echo "jog-scratch-sandbox.sh: --inner is this script's own re-exec flag; run it as: bash $0 <new-private-dir> [BOARD ...]" >&2
    exit 2
fi
board=${3:?board required}
image=$(image_of "$board")
R=$W/$board-root
lower=$(echo "$board" | tr A-Z a-z)
mount --make-rprivate /
ip link set lo up
mkdir -p "$R"
mount -o loop "$W/$(basename "$image")/rootfs.ext2" "$R"
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" "$R/tmp/home" \
    "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles"
chroot "$R" /bin/mkdir -p /var/volatile/tmp /var/volatile/log /var/volatile/cache
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
# Real OpenGL like the shadow-twin: the host's DRM device with a headless 1280 x 800 screen and the host's armhf Mesa (llvmpipe).
mkdir -p "$R/dev/dri"
mount --bind /dev/dri "$R/dev/dri"
for d in class devices bus; do
    mkdir -p "$R/sys/$d"
    mount --bind "/sys/$d" "$R/sys/$d"
    mount -o remount,bind,ro "$R/sys/$d"
done
mkdir -p "$R/usr/lib/arm-linux-gnueabihf"
mount --bind /usr/lib/arm-linux-gnueabihf "$R/usr/lib/arm-linux-gnueabihf"
mount -o remount,bind,ro "$R/usr/lib/arm-linux-gnueabihf"
mkdir -p "$R/usr/share/glvnd" "$R/usr/share/drirc.d"
for d in glvnd drirc.d; do [ -d /usr/share/$d ] && mount --bind /usr/share/$d "$R/usr/share/$d" && mount -o remount,bind,ro "$R/usr/share/$d"; done
mount --bind /usr/lib/arm-linux-gnueabihf/ld-linux-armhf.so.3 "$R/lib/ld-linux-armhf.so.3"
printf '{"device": "/dev/dri/card0", "headless": "1280x800", "hwcursor": false}\n' > "$W/$board-screen.json"
for c in Default "$board"; do
    [ -f "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json" ] &&
        mount --bind "$W/$board-screen.json" "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json"
done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
preload=/tmp/alsa-null-fixture.so:/tmp/libengine-ui-hook.so
if [ -f "$W/capture-fixture.so" ]; then
    # The hook's capture tap runs before the fixture (preloaded after it), as on a deck before the ALSA driver; card 0 is
    # the board's own sound card, as the hook's DVS capture check reads it.
    if [ ! -d "$R/sys/class/sound" ]; then
        # A host without a sound class (no mount point under the read-only bind): a private /sys/class with the host's
        # entries bound read-only, and room for the board's card.
        umount "$R/sys/class"
        mount -t tmpfs tmpfs "$R/sys/class"
        for c in /sys/class/*; do
            mkdir -p "$R/sys/class/${c##*/}"
            mount --bind "$c" "$R/sys/class/${c##*/}"
            mount -o remount,bind,ro "$R/sys/class/${c##*/}"
        done
        mkdir -p "$R/sys/class/sound"
    fi
    mount -t tmpfs tmpfs "$R/sys/class/sound"
    mkdir -p "$R/sys/class/sound/card0"
    if [ "$board" = JC11 ]; then printf 'PRIME 4 Audio\n'; else printf '%s\n' "$board"; fi > "$R/sys/class/sound/card0/id"
    cp "$W/capture-fixture.so" "$R/tmp/capture-fixture.so"
    preload=/tmp/libengine-ui-hook.so:/tmp/capture-fixture.so
fi
if [ -f "$W/ctlseq.so" ]; then cp "$W/ctlseq.so" "$R/tmp/ctlseq.so"; preload=$preload:/tmp/ctlseq.so; fi
printf '%s\0' "$board" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf "inmusic,$lower\0rockchip,rk3288\0" > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/$board-interrupts"
mount --bind "$W/$board-interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
printf 'f\n' > "$R/proc/irq/41/smp_affinity"
printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"
# The hook only starts when LD_PRELOAD names libengine-ui-hook.so.
cp "$W/libengine-ui-hook.so" "$R/tmp/libengine-ui-hook.so"
cp "$W/alsa-null-fixture.so" "$R/tmp/alsa-null-fixture.so"
cp "$W/jog-1.wav" "$W/jog-2.wav" "$R/data/music/"
# JOG_STOCK=1: stock QML everywhere: the pack holds only the probe. JOG_STOCK=all also switches off every hook
# feature but ui-packs (which carries the probe); the sandbox's null sound card then crashes Engine at the first load.
if [ "${JOG_STOCK:-0}" != 0 ]; then
    mkdir -p "$R/data/enginex/ui/packs/en"
    [ "$JOG_STOCK" != all ] || JOG_HOOK_DISABLE="$(sed -n 's/^ *X([A-Z0-9_]*, "\([a-z0-9-]*\)").*/\1/p' "$REPO/tools/ui-mod/hook_features.h" | grep -vx ui-packs | tr '\n' ' ') ${JOG_HOOK_DISABLE:-}"
    export JOG_HOOK_DISABLE
else
    cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"
fi
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
# The jog modules of one deck as the board's assignment file places them (JogWheel, and Wheel or Vinyl).
stock=$R/usr/Engine/AssignmentFiles/PresetAssignmentFiles/$board/${board}_Controller_Assignments.qml
python3 -I - "$stock" "$W/$board-modules.qml" <<'PY'
import re, sys
text = open(sys.argv[1], encoding="utf-8").read().split("\n")
out, i = [], 0
while i < len(text):
    m = re.match(r"^(\s*)(JogWheel|Wheel|Vinyl) \{\s*$", text[i])
    if not m:
        i += 1
        continue
    depth, block = 0, []
    while i < len(text):
        depth += text[i].count("{") - text[i].count("}")
        block.append(text[i])
        i += 1
        if depth == 0:
            break
    names = [re.match(r"^\s*(\w+)", b).group(1) for b in block[:1]]
    if names[0] not in [re.match(r"^\s*(\w+)", o).group(1) for o in out if re.match(r"^\s*(JogWheel|Wheel|Vinyl) \{", o)]:
        indent = len(m.group(1))
        out.extend("    " + b[indent:] if b.strip() else "" for b in block)
if not any(re.match(r"^\s*JogWheel \{", o) for o in out):
    sys.exit("no JogWheel module in " + sys.argv[1])
open(sys.argv[2], "w", encoding="utf-8").write("\n".join(out) + "\n")
PY
sed 's/^/  module| /' "$W/$board-modules.qml"
python3 -I - "$W/probe.qml" "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml" \
    "$board" "$ARM" "$W/$board-modules.qml" <<'PY'
import sys
src, out, board, arm, modules = sys.argv[1:]
text = open(src, encoding="utf-8").read()
mods = open(modules, encoding="utf-8").read().rstrip("\n")
js = mods.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n")
import os
extra = [("@" + kv.split("=", 1)[0] + "@", kv.split("=", 1)[1]) for kv in os.environ.get("JOG_PROBE_VARS", "").split() if "=" in kv]
for key, value in [("@BOARD@", board), ("@ARM@", arm), ("@MODULES@", js)] + extra:
    text = text.replace(key, value)
open(out, "w", encoding="utf-8").write(text)
PY
printf 'lang=en\n' > "$R/data/enginex/ui/settings.conf"
# JOG_HOOK_DISABLE='name ...': hook features switched off for this run (/data/enginex/hook-disable.conf), e.g.
# "bluetooth" for Engine's own Bluetooth config. ui-packs carries the probe and must stay on.
[ -z "${JOG_HOOK_DISABLE:-}" ] || printf '%s\n' $JOG_HOOK_DISABLE > "$R/data/enginex/hook-disable.conf"
for kv in ${JOG_SETTINGS:-}; do printf '%s\n' "$kv" >> "$R/data/enginex/ui/settings.conf"; done
sed 's/^/  settings.conf| /' "$R/data/enginex/ui/settings.conf"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/$board-dbus.log" 2>&1 || true
# JOG_FAKE_BLUEZ=1: a stand-in BlueZ (tools/az01-packer/fake-bluez.py, host python3 with gi) owns org.bluez on the
# chroot's system bus: one adapter and one connected phone streaming A2DP with a playing AVRCP player. Its calls are
# logged to $board-bluez.log; the probe drives it on 127.0.0.1:8097 (/disconnect, /connect, /pause, /play).
bluez_pid=
start_fake_bluez() {
    [ "${JOG_FAKE_BLUEZ:-0}" = 1 ] || return 0
    for _ in $(seq 50); do [ -S "$R/run/dbus/system_bus_socket" ] && break; sleep 0.1; done
    python3 -I "$REPO/tools/az01-packer/fake-bluez.py" "$R/run/dbus/system_bus_socket" "$W/$board-bluez.log" 8097 \
        > "$W/$board-bluez.err" 2>&1 &
    bluez_pid=$!
    for _ in $(seq 50); do grep -q '^.* OWN org.bluez' "$W/$board-bluez.log" 2>/dev/null && break; sleep 0.1; done
    grep -q ' OWN org.bluez' "$W/$board-bluez.log" 2>/dev/null || { echo "fake BlueZ did not start:" >&2; cat "$W/$board-bluez.err" >&2; }
}
start_fake_bluez
sync_pid=
if [ -f "$W/suite" ]; then
    cp "$W/suite" "$R/tmp/enginex-suite"; ln -sf enginex-suite "$R/tmp/stream-sync"
    dvsd_env=
    if [ -f "$W/enginex-dvsd" ]; then cp "$W/enginex-dvsd" "$R/tmp/enginex-dvsd"; dvsd_env=ENGINEX_DVSD_BIN=/tmp/enginex-dvsd; fi
    # The real stream-sync: Engine's EmbeddedMain.qml reads /v1/enginex/ui (and /v1/enginex/dvs/status) from it.
    chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib \
        $dvsd_env /tmp/stream-sync --deemixd= --disable-guard --listen :8080 > "$W/$board-stream-sync.log" 2>&1 &
    sync_pid=$!
    python3 -I - <<'PY'
import socket, time
for _ in range(150):
    try:
        with socket.create_connection(("127.0.0.1", 8080), 0.1): break
    except OSError: time.sleep(0.1)
PY
fi
log=$W/$board-engine.log
ctl_env=()
while IFS='=' read -r k v; do ctl_env+=("$k=$v"); done < <(env | grep '^CTLSEQ_' || true)
# PRIME 4 loads no track on the 4-channel card named after the board: its own card, as dvs-sandbox.sh gives it.
outs=4 card=$board
[ "$board" != JC11 ] || { outs=8 card="PRIME 4 Audio"; }
engine_rc=0
# The probe imports ControlSurfaceModules from Engine's qrc, as the controller engine does.
timeout --kill-after=5s "${JOG_TIMEOUT:-300}s" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib:/usr/qt/lib \
    LD_PRELOAD=$preload SBX_CARD="$card" SBX_OUT=$outs SBX_IN=2 SBX_CLOCK_HZ=48000 SBX_HEADLESS_VSYNC=1 \
    SBX_TRIGGER_FILE=/tmp/no-timecode SBX_SCENARIO_WAV=/tmp/no-timecode.wav SBX_LEAK_LOG=/tmp/capture-leak.txt \
    QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe LP_NUM_THREADS=2 \
    QML_IMPORT_PATH=:/airAssignments::/ControlSurfaceModules QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
    CTLSEQ_TRACE=/tmp/ctlseq-trace.log "${ctl_env[@]}" \
    /usr/Engine/Engine -d0 > "$log" 2>&1 || engine_rc=$?
# JOG_RESTART=1: start Engine a second time on the same /data (what survives a reboot: Engine's saved state, the
# stand-in phone still connected). The same probe runs again (the pack as installed; its first lines show the restored
# state); its log is $board-engine-2.log, Engine's saved state after each run is in $board-state-1/ and -2/.
if [ "${JOG_RESTART:-0}" = 1 ]; then
    find "$R/data" -type f -newer "$R/data/enginex/ui/settings.conf" 2>/dev/null | sed "s|^$R||" | sort > "$W/$board-data-files.txt" || true
    save_state() {  # Engine's own saved state after run $1 (what a reboot reads back)
        mkdir -p "$W/$board-state-$1"
        cp -a "$R/data/AppDataUser/AIR Music Technology/Engine/State/." "$W/$board-state-$1/" 2>/dev/null || true
        find "$R/data/.config" -name Engine.conf -exec cp {} "$W/$board-state-$1/" \; 2>/dev/null || true
        cp "$R/data/AppDataUser/AIR Music Technology/Engine/DeviceConfiguration.json" "$W/$board-state-$1/" 2>/dev/null || true
    }
    save_state 1
    timeout --kill-after=5s "${JOG_TIMEOUT:-300}s" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
        LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib:/usr/qt/lib \
        LD_PRELOAD=$preload SBX_CARD="$card" SBX_OUT=$outs SBX_IN=2 SBX_CLOCK_HZ=48000 SBX_HEADLESS_VSYNC=1 \
        SBX_TRIGGER_FILE=/tmp/no-timecode SBX_SCENARIO_WAV=/tmp/no-timecode.wav SBX_LEAK_LOG=/tmp/capture-leak.txt \
        QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe LP_NUM_THREADS=2 \
        QML_IMPORT_PATH=:/airAssignments::/ControlSurfaceModules QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
        CTLSEQ_TRACE=/tmp/ctlseq-trace-2.log "${ctl_env[@]}" \
        /usr/Engine/Engine -d0 > "$W/$board-engine-2.log" 2>&1 || true
    save_state 2
    grep -aE 'JMID ' "$W/$board-engine-2.log" | sed 's/ *\[20[0-9T:.Z-]*\].*//; s/^\[W\] /restart| /' | cut -c1-260
fi
[ ! -f "$R/tmp/ctlseq-trace.log" ] || cp "$R/tmp/ctlseq-trace.log" "$W/$board-trace.log"
if [ -n "$bluez_pid" ]; then kill "$bluez_pid" 2>/dev/null || true; wait "$bluez_pid" 2>/dev/null || true; fi
if [ -n "$sync_pid" ]; then kill "$sync_pid" 2>/dev/null || true; wait "$sync_pid" 2>/dev/null || true; fi
grep -aq "engine-ui-hook: Engine " "$log" || { echo "$board: the hook did not start (Engine exit $engine_rc)" >&2; exit 1; }
grep -aE 'JOGSBX|MSPM (BOOT|MODE|LOADED|PHASE|DONE|ERROR)|JMID ' "$log" | sed 's/ *\[20[0-9T:.Z-]*\].*//; s/^\[W\] //' | cut -c1-260
grep -a -E '^\[W\] (qrc|file):/.*(jog-|JogWheel|Wheel\.qml|Vinyl)' "$log" | sed 's/ *\[20[0-9T:.Z-]*\].*//' | sort -u | head -n 12 || true
# jog-midi-probe.qml judges itself: "JMID DONE|PASS|" when every jog check passed.
if grep -aq "JMID DONE|PASS|$board-$ARM|" "$log"; then echo "$board $ARM JOG_MIDI_PASS"; exit 0; fi
if grep -aq "JMID DONE|FAIL|$board-$ARM|" "$log"; then echo "$board $ARM JOG_MIDI_FAIL"; exit 1; fi
if [ -n "${JOG_PROBE:-}" ] && grep -aq "MSPM DONE|$board-$ARM|" "$log"; then
    # meter-led-probe.qml: the panel's level meter LEDs (VUMeter, CC 32 = channel 1, CC 33 = channel 2, status 0xBF) in
    # VU Meter Mode "Channel" must follow their own deck: both lit while both play, the playing deck's column lit and the
    # other one down to 0 while one plays. ("Main" shows the master on both columns, stock: reported, not judged.)
    [ -f "$W/$board-trace.log" ] || { echo "$board $ARM METER_FAIL (no panel trace)"; exit 1; }
    # (set -e: the verdict's exit status is read by the if, never left to stop the script)
    if python3 -I - "$W/$board-trace.log" "$board" "$ARM" <<'PY'
import re, sys
trace, board, arm = sys.argv[1:]
cols, cur = {}, "pre"
for line in open(trace, errors="replace"):
    m = re.match(r"\s*[\d.]+ MARK (\S+)", line)
    if m:
        cur = m.group(1); continue
    m = re.match(r"\s*[\d.]+ OUT BF (20|21) ([0-9A-F]{2})", line)
    if m:
        cols.setdefault(cur, {32: [], 33: []})[32 if m.group(1) == "20" else 33].append(int(m.group(2), 16))
def lit(ph, cc): return any(v >= 14 for v in cols.get(ph, {}).get(cc, []))   # 14: the first LED of the column
def down(ph, cc):
    v = cols.get(ph, {}).get(cc, [])
    return not v or v[-1] == 0
checks = [("Channel-both", "column 1 (deck 1) lit", lit("Channel-both", 32)), ("Channel-both", "column 2 (deck 2) lit", lit("Channel-both", 33)),
          ("Channel-deck1", "column 1 lit", lit("Channel-deck1", 32)), ("Channel-deck1", "column 2 down", down("Channel-deck1", 33)),
          ("Channel-deck2", "column 2 lit", lit("Channel-deck2", 33)), ("Channel-deck2", "column 1 down", down("Channel-deck2", 32))]
for ph, what, ok in checks:
    print(f"METER {'PASS' if ok else 'FAIL'}|{board}-{arm}|{ph}: {what}| CC32 {cols.get(ph, {}).get(32, [])[:24]} CC33 {cols.get(ph, {}).get(33, [])[:24]}")
for ph in ("Main-both", "Main-deck1", "Main-deck2"):
    c = cols.get(ph, {32: [], 33: []})
    print(f"METER INFO|{board}-{arm}|{ph}: same values on both columns={c[32] == c[33]} (stock Main mode shows the master)")
sys.exit(0 if all(ok for _, _, ok in checks) else 1)
PY
    then echo "$board $ARM METER_PASS"; exit 0; fi
    echo "$board $ARM METER_FAIL"; exit 1
fi
if grep -aq "JOGSBX DONE|PASS|$board-$ARM|" "$log"; then echo "$board $ARM JOG_SCRATCH_PASS"; exit 0; fi
echo "$board $ARM JOG_SCRATCH_FAIL (Engine exit $engine_rc)"
exit 1
