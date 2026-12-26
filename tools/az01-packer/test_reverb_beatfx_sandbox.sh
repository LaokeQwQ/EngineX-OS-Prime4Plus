#!/usr/bin/env bash
# #509 (#207 / #369), sandbox only, native ARM build host: runs the stock Engine 5.4.0 of PRIME 4 (JC11) with the
# repo's UI hook and tools/az01-packer/test_reverb_beatfx_540.c preloaded. The driver renders the real Beat FX
# Reverb offline and prints BFXREVERB PASS/FAIL lines (see the driver for the checks).
#   enginex-run sandbox -- bash tools/az01-packer/test_reverb_beatfx_sandbox.sh <new-private-dir>
# BFX_HOOK picks another hook build (default rootfs-overlay/etc/enginex/libengine-ui-hook.so), BFX_ROOTFS and
# BFX_PACKS reuse an extracted 5.4.0 PRIME 4 rootfs.ext2 and build_packs.py output, BFX_TIMEOUT (default 480) caps Engine.
. "${ENGINEX_MIGRATION:-$(git rev-parse --show-toplevel 2>/dev/null)/rootfs-overlay/usr/libexec/enginex-migration}" 2>/dev/null || true
LAB=${ENGINEX_LAB:-${legacy_lab:?set ENGINEX_LAB: the lab path comes from enginex-migration}}
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
if [ "${2:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    mkdir -p "$W"
    if [ -n "${BFX_ROOTFS:-}" ]; then
        cp "$BFX_ROOTFS" "$W/rootfs.ext2"
    else
        python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/fw-5.4.0/PRIME4-5.4.0-Update.img" --output "$W/unpacked" > "$W/unpack.log"
        mv "$W/unpacked/rootfs.ext2" "$W/rootfs.ext2"
        rm -rf --one-file-system "$W/unpacked"
    fi
    if [ -n "${BFX_PACKS:-}" ]; then cp -a "$BFX_PACKS" "$W/packs"; else
        python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"; fi
    arm-linux-gnueabihf-gcc -O2 -mfpu=neon-vfpv4 -shared -fPIC -Wall -Wextra -Werror -I "$REPO/tools/ui-mod" -o "$W/driver.so" \
        "$REPO/tools/az01-packer/test_reverb_beatfx_540.c" -lpthread -lm
    cp "${BFX_HOOK:-$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so}" "$W/hook.so"
    unshare -m -n -p -f --kill-child bash "$0" "$W" --inner
    exit
fi
mount --make-rprivate /
ip link set lo up
R="$W/root"
mkdir -p "$R"
mount -o loop,ro "$W/rootfs.ext2" "$R"
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/run/dbus" "$R/tmp/home" \
    "$R/data/enginex/ui/packs" "$R/sys/devices/system/cpu"
for f in online possible present; do printf '0-3\n' > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
printf 'JC11\0' > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,jc11\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
mount --bind "$W/interrupts" "$R/proc/interrupts"
# Engine pins the fake ttyS0 IRQ to CPU 0: a tmpfs keeps it off the host's /proc/irq.
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
printf 'f\n' > "$R/proc/irq/41/smp_affinity"
printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"
cp "$W/hook.so" "$R/tmp/libengine-ui-hook.so"
cp "$W/driver.so" "$R/tmp/driver.so"
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/en"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
printf 'import QtQuick 2.12\nItem {}\n' > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
printf 'lang=en\nreverb_off_tail=off\n' > "$R/data/enginex/ui/settings.conf"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/dbus.log" 2>&1 || true
set +e
# No audio device in the sandbox, so Engine's own audio thread never runs the unit; only the driver does.
timeout --kill-after=5s "${BFX_TIMEOUT:-480}s" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/qt/lib LD_PRELOAD=/tmp/libengine-ui-hook.so:/tmp/driver.so QT_QPA_PLATFORM=offscreen \
    QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 /usr/Engine/Engine -d0 > "$W/engine.log" 2>&1
rc=$?
set -e
grep -aE '^BFXREVERB |engine-ui-hook: applied 0x1825ac8' "$W/engine.log" | cut -c1-240 || true
case "$rc" in 0|124|137) ;; *) echo "Engine exited $rc" >&2; exit 1 ;; esac
grep -aq '^BFXREVERB done|PASS' "$W/engine.log"
! grep -aq '^BFXREVERB FAIL' "$W/engine.log"
