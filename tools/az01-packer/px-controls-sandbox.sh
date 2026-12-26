#!/bin/bash
# Sandbox only, ARM build host as root (#342): does every control of the Beat FX unit reach the PX effects? It runs a board's real
# 5.4.0 Engine with the EngineX pack, the hook and enginex-suite, plays a known track through the real mixer and FX unit, moves the
# controls as the panel does, and records what Engine hands to the sound card (px-controls-fixture.c).
#   bash tools/az01-packer/px-controls-sandbox.sh <new-private-dir> <board> [plan]
# Boards: JP11 JC11 JC16 (first generation), JP20 JP21 JP11S JC11S (second generation). Plans are in px-controls-probe.qml
# (look echo tone second restart steps; default: tone). PXC_HOOK=<hook.so> (default: the tracked one), PXC_ROOTFS=<rootfs.ext2>, PXC_PACKS=<build_packs output> and
# PXC_SUITE=<armhf enginex-suite> reuse earlier builds. PXC_THEN=<plan>: then restart Engine on the same /data with that plan (restart). PXC_SETTINGS is extra settings.conf text, PXC_SECONDS (120) the limit.
# Output: <dir>/qt.tsv, engine.log, marks.tsv, out.s32 (S32_LE stereo), and the report of px_controls_report.py.
# Run it in an enginex-run sandbox slot.
. "${ENGINEX_MIGRATION:-$(git rev-parse --show-toplevel)/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
BOARD=${2:?board required}
PLAN=${3:-tone}
LAB=$ENGINEX_LAB
case "$BOARD" in
    JP11) KIND=gen1 IMAGE=fw-5.4.0/PRIMEGO ;;
    JC11) KIND=gen1 IMAGE=fw-5.4.0/PRIME4 ;;
    JC16) KIND=gen1 IMAGE=fw-5.4.0/PRIME2 ;;
    JP20) KIND=gen2 IMAGE=fw-5.4.0/SCLIVE2 ;;
    JP21) KIND=gen2 IMAGE=fw-5.4.0/SCLIVE4 ;;
    JP11S) KIND=gen2 IMAGE=fw-5.4.0-gen2/PRIMEGOPLUS ;;
    JC11S) KIND=gen2 IMAGE=fw-5.4.0-gen2/PRIME4PLUS ;;
    *) echo "no PX list on board $BOARD" >&2; exit 2 ;;
esac

if [ "${4:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    mkdir -p "$W/music"
    if [ -n "${PXC_ROOTFS:-}" ]; then
        ln -s "$(realpath "$PXC_ROOTFS")" "$W/rootfs.ext2"
    elif [ "$KIND" = gen1 ]; then
        python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/$IMAGE-5.4.0-Update.img" --output "$W/unpacked" > "$W/unpack.log"
        mv "$W/unpacked/rootfs.ext2" "$W/rootfs.ext2"
        rm -rf "$W/unpacked"
    else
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
    fi
    if [ -n "${PXC_PACKS:-}" ]; then ln -s "$(realpath "$PXC_PACKS")" "$W/packs"; else
        python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"; fi
    if [ -n "${PXC_SUITE:-}" ]; then ln -s "$(realpath "$PXC_SUITE")" "$W/enginex-suite"; else
        (cd "$REPO" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$W/enginex-suite" ./cmd/enginex-suite); fi
    cp "${PXC_HOOK:-$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so}" "$W/libengine-ui-hook.so"
    cc="arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC"
    $cc -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    $cc -o "$W/qtlog.so" "$REPO/tools/az01-packer/ui-monkey-log.c" -ldl -lpthread
    $cc -o "$W/pxc.so" "$REPO/tools/az01-packer/px-controls-fixture.c" -ldl -lpthread
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-null.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    python3 "$REPO/tools/az01-packer/px_controls_report.py" --tracks "$W/music"
    unshare -m -n -p -f --kill-child bash "$0" "$W" "$BOARD" "$PLAN" --inner
    exec python3 -I "$REPO/tools/az01-packer/px_controls_report.py" "$W"
fi

R=$W/root
mkdir -p "$R"
mount --make-rprivate /
ip link set lo up
mount -o loop,ro "$W/rootfs.ext2" "$R"
for d in tmp run dev data sys var/volatile; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R"/var/volatile/{tmp,log,cache} "$R"/dev/{shm,pts} "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" \
    "$R/tmp/home" "$R/tmp/lib" "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles" "$R/data/AppDataUser/AIR Music Technology/Engine/State"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=${BOARD,,} extra=
[ "$KIND" = gen1 ] || { extra='inmusic,az05\0'; [ "$BOARD" != JC11S ] || extra='inmusic,az01\0'; }
printf '%s\0' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf "inmusic,$lower\0${extra}rockchip,rk3288\0" > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
mount --bind "$W/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
echo f > "$R/proc/irq/41/smp_affinity"; echo 0-3 > "$R/proc/irq/41/smp_affinity_list"
# Mains power and a full battery: without them the PRIME GO takes it for empty and powers off.
mkdir -p "$R"/sys/class/power_supply/{az01-ac-power,sbs-3-000b}
echo 1 > "$R/sys/class/power_supply/az01-ac-power/online"
echo 1 > "$R/sys/class/power_supply/sbs-3-000b/present"
echo 100 > "$R/sys/class/power_supply/sbs-3-000b/capacity"
# Nothing in here may touch the machine: the same recording stand-ins as ui-monkey.sh.
printf '#!/bin/sh\necho "$0 $*" >> /tmp/blocked.log\nexit 0\n' > "$R/run/blocked"; chmod +x "$R/run/blocked"
for f in /sbin/reboot /sbin/poweroff /sbin/shutdown /sbin/halt /usr/bin/systemctl /usr/sbin/kexec /usr/sbin/az01-update /usr/bin/timedatectl \
    /usr/Engine/Scripts/encrypt-fs.sh /usr/Engine/Scripts/factory-reset.sh /usr/Engine/Reporter; do
    t=$(chroot "$R" /bin/readlink -f "$f" 2>/dev/null || true)
    [ -n "$t" ] && [ -f "$R$t" ] && [ "${t##*/}" != busybox ] && [ "${t##*/}" != busybox.nosuid ] && mount --bind "$R/run/blocked" "$R$t"
done
cp "$W/libengine-ui-hook.so" "$W/alsa-null.so" "$W/qtlog.so" "$W/pxc.so" "$W/identity.so" "$R/tmp/lib/"
preload=/tmp/lib/qtlog.so:/tmp/lib/pxc.so:/tmp/lib/alsa-null.so:/tmp/lib/libengine-ui-hook.so
[ "$KIND" = gen1 ] || preload=/tmp/lib/identity.so:$preload
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"
for d in shared:packs icons:; do [ ! -d "$W/packs/${d%:*}" ] || cp -a "$W/packs/${d%:*}" "$R/data/enginex/ui/${d#*:}/"; done
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
sed "s/@BOARD@/$BOARD/g; s/@PLAN@/$PLAN/g" "$REPO/tools/az01-packer/px-controls-probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
cp "$W"/music/*.wav "$R/data/music/"
printf 'lang=en\n%b' "${PXC_SETTINGS:-}" > "$R/data/enginex/ui/settings.conf"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/dbus.log" 2>&1 || true
drop="setpriv --bounding-set=-sys_time,-sys_boot,-sys_module,-sys_rawio,-syslog,-wake_alarm"
cp -L "$W/enginex-suite" "$R/tmp/enginex-suite"
$drop chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home /tmp/enginex-suite stream-sync \
    --listen 127.0.0.1:8080 --disable-guard --embed-prolink=false --state-dir /tmp/home/state > "$W/stream-sync.log" 2>&1 &
suite=$!
for _ in $(seq 100); do (exec 3<>/dev/tcp/127.0.0.1/8080) 2>/dev/null && break; sleep 0.1; done
printf '{"screens":[{"name":"panel","x":0,"y":0,"width":1280,"height":800,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n' > "$R/tmp/lib/screen.json"
# The sound card's name as Engine looks for it: the plus models go by the first generation's.
case "$BOARD" in JC11 | JC11S) card="PRIME 4 Audio" ;; JP11S) card=JP11 ;; *) card=$BOARD ;; esac
run_engine() {
$drop chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib LD_PRELOAD="$preload" \
    QT_QPA_PLATFORM=offscreen:configfile=/tmp/lib/screen.json QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 ENGINEX_BOOTVID=0 UIMONKEY_LOG=/tmp/qt.tsv \
    SBX_CARD="${PXC_CARD:-$card}" SBX_OUT=8 SBX_IN=2 SBX_CLOCK_HZ=48000 PXC_OUT=/tmp/out.s32 PXC_MARKS=/tmp/marks.tsv PXC_PAIR="${PXC_PAIR:-0}" \
    /usr/Engine/Engine -d0 -noSplashScreen > "$W/engine.log" 2>&1 &
engine=$!
}
run_engine
start=$SECONDS why=exit
while kill -0 "$engine" 2>/dev/null; do
    sleep 0.5
    if grep -aq 'PXC DONE|' "$R/tmp/qt.tsv" 2>/dev/null; then why=done; elif grep -aq 'QmlWarnings.qml.*Error' "$R/tmp/qt.tsv" 2>/dev/null; then why="probe error"; elif [ $((SECONDS - start)) -gt "${PXC_SECONDS:-120}" ]; then why=timeout; else continue; fi
    if [ "$why" = done ] && [ -n "${PXC_THEN:-}" ]; then # quit as the deck does, keep its /data, start again with the next plan
        kill -TERM "$engine" 2>/dev/null || true; for _ in $(seq 40); do kill -0 "$engine" 2>/dev/null || break; sleep 0.5; done
        kill -KILL "$engine" 2>/dev/null || true; wait "$engine" 2>/dev/null || true
        for f in qt.tsv marks.tsv out.s32; do mv "$R/tmp/$f" "$W/first-$f" 2>/dev/null || true; done
        sed -i "s/readonly property string plan: \"$PLAN\"/readonly property string plan: \"$PXC_THEN\"/" "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
        rm -f "$R"/data/enginex/ui/packs/*/.pack.bin; PXC_THEN=
        run_engine; continue
    fi
    kill -KILL "$engine" 2>/dev/null || true
    break
done
wait "$engine" 2>/dev/null || true
kill "$suite" 2>/dev/null || true
for f in qt.tsv marks.tsv out.s32 engine-quit-reason blocked.log; do cp "$R/tmp/$f" "$W/" 2>/dev/null || true; done
echo "PXC $BOARD $PLAN: $why after $((SECONDS - start)) s"
