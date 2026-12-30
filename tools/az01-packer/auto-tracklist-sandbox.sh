#!/usr/bin/env bash
# Auto Tracklist on Record (#199) with the real PRIME 4 (JC11) Engine 5.4.0: two tracks go through Engine's own mixer into
# Engine's own recorder on a FAT stick, and the driver checks the WAV and the files beside it.
#
# Native ARM build host, as root:
#   bash tools/az01-packer/auto-tracklist-sandbox.sh <new-private-dir> [scenario ...]
# It prepares first and only then waits for one of the host's sandbox slots (enginex-run).
# ATL_BUILDER=<build_packs.py> builds the pack from another tree (the base, to show the failure).
# ATL_DRIVER=<file.py> runs another driver.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
HERE=$REPO/tools/az01-packer
W=$(realpath -m "${1:?private sandbox directory required}")
LAB=${ENGINEX_LAB:-$legacy_lab}
R=$W/root

if [ "${ATL_INNER:-}" != 1 ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    IMG=$(ls "$LAB"/release-5.4.0*/PRIME4-*-JC11*-Update.img | tail -1)
    mkdir -p "$W"
    # The three slow steps do not depend on each other.
    python3 "$HERE/az01_packer.py" unpack "$IMG" --output "$W/JC11" > "$W/unpack.json" 2>&1 & unpack=$!
    python3 "${ATL_BUILDER:-$REPO/tools/ui-mod/build_packs.py}" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log" 2>&1 & packs=$!
    ( . /etc/profile.d/buildtools.sh
      cd "$REPO" && GOFLAGS=-buildvcs=false GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$W/suite" ./cmd/enginex-suite ) & suite=$!
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-fixture.so" "$HERE/dvs-sandbox-fixture.c" -ldl -lm
    wait $unpack || { cat "$W/unpack.json" >&2; exit 1; }
    wait $packs || { tail -20 "$W/packs.log" >&2; exit 1; }
    wait $suite
    export ATL_INNER=1
    rc=0
    slot=(); command -v enginex-run > /dev/null && slot=(enginex-run sandbox --)
    "${slot[@]}" unshare -m -n -p -f --kill-child --propagation private bash "$0" "$@" || rc=$?
    exit $rc
fi

mount --make-rprivate /
mount -t proc proc /proc
ip link set lo up
mkdir -p "$R"
mount -o loop "$W/JC11/rootfs.ext2" "$R"
for d in tmp run dev data sys media; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" "$R/run/enginex" \
    "$R/tmp/home" "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles"
chroot "$R" /bin/mkdir -p /var/volatile/tmp /var/volatile/log /var/volatile/cache
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
mkdir -p "$R/dev/dri"
mount --bind /dev/dri "$R/dev/dri"
for d in devices bus dev; do
    mkdir -p "$R/sys/$d"; mount --bind "/sys/$d" "$R/sys/$d"; mount -o remount,bind,ro "$R/sys/$d"
done
mkdir -p "$R/sys/class/sound/card0"
printf 'PRIME 4 Audio\n' > "$R/sys/class/sound/card0/id"
mkdir -p "$R/usr/lib/arm-linux-gnueabihf"
mount --bind /usr/lib/arm-linux-gnueabihf "$R/usr/lib/arm-linux-gnueabihf"
mount -o remount,bind,ro "$R/usr/lib/arm-linux-gnueabihf"
mkdir -p "$R/usr/share/glvnd" "$R/usr/share/drirc.d"
for d in glvnd drirc.d; do
    [ -d "/usr/share/$d" ] && mount --bind "/usr/share/$d" "$R/usr/share/$d" && mount -o remount,bind,ro "$R/usr/share/$d"
done
mount --bind /usr/lib/arm-linux-gnueabihf/ld-linux-armhf.so.3 "$R/lib/ld-linux-armhf.so.3"
printf '{"device": "/dev/dri/card0", "headless": "1280x800", "hwcursor": false}\n' > "$W/screen.json"
for c in Default JC11; do
    [ -f "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json" ] &&
        mount --bind "$W/screen.json" "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json"
done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
printf 'JC11\0' > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,jc11\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
mount --bind "$W/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
printf 'f\n' > "$R/proc/irq/41/smp_affinity"
printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"

cp "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$W/alsa-fixture.so" "$R/tmp/"
cp "$W/suite" "$R/tmp/enginex-suite"; ln -sf enginex-suite "$R/tmp/stream-sync"
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
cp "$HERE/auto-tracklist-probe.qml" "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
printf 'lang=en\n' > "$R/data/enginex/ui/settings.conf"
. "$REPO/tools/az01-packer/deck-root.sh"
deck_root_readonly "$R" # as every deck mounts it (#451)
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/dbus.log" 2>&1 || true
rc=0
python3 -B "${ATL_DRIVER:-$HERE/auto_tracklist_driver.py}" "$W" "${@:2}" || rc=$?
exit $rc
