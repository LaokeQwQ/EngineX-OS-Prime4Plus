#!/usr/bin/env bash
# The start of a second-generation unit (#475), from systemd to the first screen of the hooked Engine, with nothing replaced that matters:
# the image's own systemd is PID 1 of a private PID, mount, network and cgroup namespace on the image's own read-only root file system, the
# real official Engine starts from its engine.service, our ALSA file in /data hooks it, boot-activate.sh and the restart are the shipped ones.
# Sandbox only: /etc/ld.so.preload brings the identity fixture (the official Engine wants a deck's chip), hardware units are masked, /sys and
# the kernel's settings are read only. The end of a boot is a pulled plug: everything is killed, /data is then checked.
#
# Usage (ARM build host, root, in a slot of enginex-run):
#   gen2-start-sandbox.sh <work> prepare <JP21|NH10|JC11S|JP24|RMZ2> <second-generation Update.img>
#       <work>/data.img: a /data with that bundle installed by its own install.sh, never started
#   START_ROOTFS=<rootfs.ext2 of an EngineX image, az01_packer.py unpack> gen2-start-sandbox.sh <work> prepare JP07
#       a first-generation unit: everything of ours is in its root file system, /data is empty. START_REPO brings the checkout's engine-ui-guard
#   gen2-start-sandbox.sh <work> boot <name>
#       one boot from a copy of it. <work>/<name>/: journal.txt (seconds of the kernel's clock), events.txt, data.sha256, engine-fds.txt
# Variables of a boot:
#   FROM=<name>        go on with the /data that boot left (after its pulled plug), not with a fresh copy
#   START_HOOK=<so> START_REPO=<checkout>  this hook, and the boot-activate.sh of this checkout, in place of the bundle's
#   START_FILES='<source>:<path in the bundle>[:mode] ...'   more files for the bundle
#   START_DATA='<source>:<path in /data> ...'   files put anywhere in /data
#   START_ROOT='<source>:<path in the root file system>[:mode] ...'  files put over the image's own (a first-generation unit has everything of ours there)
#   START_CONF='key=value\n...'  lines for ui/settings.conf; START_TOUCH='<path in /data> ...' files to make first (enginex/ui/safe-mode)
#   START_SECONDS=90   the longest a boot may take; START_UNTIL='<regex>' ends it (default: the hooked Engine's screens are loaded)
#   START_AFTER=2      seconds it goes on after that; START_CUT=<s> pulls the plug that long after systemd's start, whatever is reached
#   START_KMS=1        Engine on the real screen of the host's card (a mode is set; alone on the host), START_CARD=card0. Default: offscreen
#   START_PICTURE=<raw>  /dev/fb0 of the host is the unit's and holds this. "black": as a unit's kernel lets it be read; START_TURN=<degrees>: how the
#                      device tree says the panel is built in (0 for the host's)
#   START_MODE=800x1280  with START_KMS: the screen says it has this mode (SYSTEM ONE)
#   START_PANEL=<degrees>  with START_KMS: the panel is built in like this, as the device tree of nearly every model says: 270 or 90 (with
#                      START_MODE=800x1280), 180 on SYSTEM ONE. The board's own screen configuration and setup-screenrotation.sh turn Engine's picture then,
#                      and the 64-bit models' start picture is turned by its own service.
#                      32-bit models: /dev/fb0 stays the host's, so START_ENV=ENGINEX_BOOTVID_DTB_ROTATION=0 as well. What the panel got:
#                      gen2_start_tool.py panel
#   START_SPLASH=<folder>  64-bit models with START_KMS: the unpacked file system of the boot image (its az0x-splash shows the start picture first, as on a unit)
#   START_CPU=<percent>  the whole unit gets that much of one core: this host is many times faster than a unit, and what the official Engine
#                      has reached when it is asked to stop depends on that. At 25 the times are about those of a real SC LIVE 4
#   START_HOLD=1       the first start of engine.service waits for /tmp/sandbox-go (something has to be there first, a drive for example)
#   START_INSIDE=<script>  run inside the unit's name spaces from the start on, with $R the unit's root
set -euo pipefail
W=$(realpath -m "${1:?work directory required}") WHAT=${2:?prepare or boot}
HERE=$(cd "$(dirname "$0")" && pwd)

GEN1=
board_of() {
    case $1 in
        JP21) EXT=${START_ROOTFS:-} IMG_REL=fw-5.4.0/SCLIVE4-5.4.0-Update.img CC=arm-linux-gnueabihf-gcc SOC=rk3288 ;;
        NH10) EXT=${START_ROOTFS:-} IMG_REL=fw-5.4.0/SCLIVE4-5.4.0-Update.img CC=arm-linux-gnueabihf-gcc SOC=rk3288 ;; # the six share it
        JP07) EXT=${START_ROOTFS:-} IMG_REL= CC=arm-linux-gnueabihf-gcc SOC=rk3288 GEN1=1 ;;
        JC11S) EXT=${START_ROOTFS:-} IMG_REL=fw-5.4.0-gen2/PRIME4PLUS-5.4.0-Update.img CC=arm-linux-gnueabihf-gcc SOC=rk3288 ;;
        JP24) EXT=${START_ROOTFS:-} IMG_REL=fw-5.4.0-gen2/PRIME4G2-5.4.0-Update.img CC=gcc SOC=rk3588 ;;
        RMZ2) EXT=${START_ROOTFS:-} IMG_REL=fw-5.4.0-gen2/SYSTEMONE-5.4.0-Update.img CC=gcc SOC=rk3588 ;;
        *) echo "unknown board $1" >&2; exit 2 ;;
    esac
}

# The root file system of the unit in $R: the image under a tmpfs overlay, /data from $1. Used by prepare (chroot) and by a boot (systemd).
unit_root() {
    local data=$1 L=$D/lower U=$D/upper
    mkdir -p "$L" "$U" "$R"
    mount -o loop,ro,noload "$EXT" "$L"
    mount -t tmpfs tmpfs "$U"
    mkdir -p "$U/up" "$U/work"
    mount -t overlay overlay -o "lowerdir=$L,upperdir=$U/up,workdir=$U/work" "$R"
    mount -t proc proc "$R/proc"
    : > "$D/empty"
    mount --bind "$R/proc/sys" "$R/proc/sys"; mount -o remount,ro,bind "$R/proc/sys"
    mount --bind "$D/empty" "$R/proc/swaps"
    [ ! -e "$R/proc/sysrq-trigger" ] || mount --bind "$D/empty" "$R/proc/sysrq-trigger"
    printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' > "$D/interrupts"
    mount --bind "$D/interrupts" "$R/proc/interrupts"
    mount -t tmpfs tmpfs "$R/proc/irq"
    local n
    for n in 41 42 43; do mkdir "$R/proc/irq/$n"; echo f > "$R/proc/irq/$n/smp_affinity"; echo 0-3 > "$R/proc/irq/$n/smp_affinity_list"; done
    mount -t tmpfs tmpfs "$R/sys"
    mkdir -p "$R/sys/fs/cgroup" "$R/sys/firmware/devicetree/base/chosen"
    for n in class devices bus; do mkdir "$R/sys/$n"; mount --bind "/sys/$n" "$R/sys/$n"; mount -o remount,bind,ro "$R/sys/$n"; done
    if [ "$BOARD" = NH10 ]; then # it has a battery, and without one its Engine switches the unit off (as fx-led-sandbox.sh)
        mount -t tmpfs tmpfs "$R/sys/class/power_supply"
        n=$R/sys/class/power_supply; mkdir "$n/az01-ac-power" "$n/sbs-3-000b"
        echo Mains > "$n/az01-ac-power/type"; echo 1 > "$n/az01-ac-power/online"
        echo Battery > "$n/sbs-3-000b/type"; echo Full > "$n/sbs-3-000b/status"; echo 1 > "$n/sbs-3-000b/present"; echo 100 > "$n/sbs-3-000b/capacity"
    fi
    printf '%s' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
    printf 'inmusic,%s\0rockchip,%s\0' "${BOARD,,}" "$SOC" > "$R/sys/firmware/devicetree/base/compatible"
    printf 'enginex-start\n' > "$R/sys/firmware/devicetree/base/serial-number"
    mount -t tmpfs tmpfs "$R/dev"
    for n in null zero full random urandom tty; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
    mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/dev/dri"
    mount -t tmpfs tmpfs "$R/dev/shm"
    [ -z "${START_KMS:-}" ] || mount --bind /dev/dri "$R/dev/dri"
    if [ -n "${START_PICTURE:-}" ]; then
        touch "$R/dev/fb0"; mount --bind /dev/fb0 "$R/dev/fb0"
        if [ "$START_PICTURE" = black ]; then cat /dev/zero > /dev/fb0 2>/dev/null || :; else cat "$START_PICTURE" > /dev/fb0 2>/dev/null || :; fi
    fi
    if [ -n "${START_TURN:-}" ]; then
        mkdir -p "$R/sys/firmware/devicetree/base/mipi@ff960000/panel@0"
        python3 -I -c 'import sys; sys.stdout.buffer.write(int(sys.argv[1]).to_bytes(4, "big"))' "$START_TURN" > "$R/sys/firmware/devicetree/base/mipi@ff960000/panel@0/rotation"
    fi
    if [ -n "${START_PANEL:-}" ]; then
        case $SOC in rk3288) n=mipi@ff960000 ;; *) n=dsi@fde20000 ;; esac
        mkdir -p "$R/sys/firmware/devicetree/base/$n/panel@0"
        python3 -I -c 'import sys; sys.stdout.buffer.write(int(sys.argv[1]).to_bytes(4, "big"))' "$START_PANEL" > "$R/sys/firmware/devicetree/base/$n/panel@0/rotation"
    fi
    mount -t tmpfs tmpfs "$R/run"
    mount -o loop "$data" "$R/data"
    mkdir -p "$R/data/$VARLIB"
    mount -t tmpfs tmpfs "$R/media"; mkdir -p "$R/media/az01-internal"
    if [ -z "$GEN1" ]; then # the first generation's Engine does not ask for the chip
        install -m 0755 "$W/identity.so" "$R/usr/lib/enginex-sandbox-identity.so"
        echo /usr/lib/enginex-sandbox-identity.so > "$R/etc/ld.so.preload"
    fi
    if [ -n "${START_KMS:-}" ]; then
        "$CC" -O2 -shared -fPIC -Wall -Wextra -o "$D/screen-format.so" "$HERE/cc-screen-format.c" -ldl
        install -m 0755 "$D/screen-format.so" "$R/usr/lib/enginex-sandbox-screen-format.so"
        echo /usr/lib/enginex-sandbox-screen-format.so >> "$R/etc/ld.so.preload"
    fi
    [ -n "${START_PANEL:-}" ] || printf 'true\n' > "$R/usr/Engine/Scripts/setup-screenrotation.sh"
    for n in /usr/Engine/Scripts/setup-prerequisites.sh /usr/Engine/Scripts/encrypt-fs.sh /usr/Engine/Scripts/cleanup "/usr/Engine/Scripts/cleanup-$BOARD.sh" \
             /usr/bin/az01-ethernet-speed /usr/sbin/az01-update /usr/bin/planck-remote-screen /bin/az01-usbmux-switch /usr/sbin/kexec /usr/bin/az0x-reset-bootcount; do
        [ -e "$R$n" ] || [ -L "$R$n" ] || continue
        rm -f "$R$n"; printf '#!/bin/sh\necho "SANDBOX %s $*" >> /tmp/sandbox-commands.txt\nexit 0\n' "$n" > "$R$n"; chmod 0755 "$R$n"
    done
}
case $WHAT in
prepare)
    BOARD=${3:?board required}
    mkdir -p "$W"; board_of "$BOARD"
    if [ -n "$GEN1" ]; then : "${EXT:?START_ROOTFS required}"; IMG=; else IMG=$(realpath "${4:?second-generation Update.img required}"); fi
    echo "$BOARD" > "$W/board"
    if [ -z "$EXT" ]; then
        EXT=$W/rootfs.ext
        [ -s "$EXT" ] || python3 -I "$HERE/gen2_start_tool.py" rootfs "${ENGINEX_LAB:?}/$IMG_REL" "$EXT"
    fi
    realpath "$EXT" > "$W/rootfs.path"
    "$CC" -O2 -shared -fPIC -Wall -Wextra -o "$W/identity.so" "$HERE/cc-fit-identity.c" -ldl
    rm -f "$W/data.img"; truncate -s 1500M "$W/data.img"; mkfs.ext4 -F -q -O encrypt -L data "$W/data.img"
    export BOARD EXT SOC IMG
    [ -z "$GEN1" ] || exit 0
    exec unshare -m bash "$0" "$W" --install
    ;;
--install)
    mount --make-rprivate /
    D=$W/prepare R=$W/prepare/root
    case $BOARD in JP24 | RMZ2) VARLIB=system/var-lib ;; *) VARLIB=system/var/overlay/lib ;; esac
    unit_root "$W/data.img"
    mount -t tmpfs tmpfs "$R/tmp"
    mount -o remount,ro,bind "$R"
    mkdir -p "$R/tmp/inst"; tail -c +129 "$IMG" | tar -xzf - -C "$R/tmp/inst"
    chroot "$R" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/tmp /bin/sh "/tmp/inst/$(ls "$R/tmp/inst")/install.sh"
    chroot "$R" cat /data/enginex/version.txt
    sync; umount -R "$R/data"
    exit 0
    ;;
boot) ;;
--inner) ;;
*) echo "prepare or boot, not $WHAT" >&2; exit 2 ;;
esac

NAME=${3:?name of the boot required}
BOARD=$(cat "$W/board"); board_of "$BOARD"; EXT=$(cat "$W/rootfs.path")
case $BOARD in JP24 | RMZ2) VARLIB=system/var-lib ;; *) VARLIB=system/var/overlay/lib ;; esac
D=$W/$NAME R=$D/root

if [ "$WHAT" = boot ]; then
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$D" ] || { echo "$D exists" >&2; exit 1; }
    mkdir -p "$D"
    if [ -n "${FROM:-}" ]; then cp --sparse=always "$W/$FROM/data.img" "$D/data.img"; else cp --sparse=always "$W/data.img" "$D/data.img"; fi
    mkdir "$D/mnt"; mount -o loop "$D/data.img" "$D/mnt"
    B=$D/mnt/enginex/bundle
    [ -z "$GEN1" ] || mkdir -p "$D/mnt/enginex/ui"
    [ -z "${START_HOOK:-}" ] || install -m 0755 "$START_HOOK" "$B/lib/libengine-ui-hook.so"
    if [ -n "${START_REPO:-}" ] && [ -z "$GEN1" ]; then
        python3 -I "$HERE/gen2_start_tool.py" activate "$START_REPO" > "$D/boot-activate.sh"
        install -m 0755 "$D/boot-activate.sh" "$B/boot-activate.sh"
    fi
    for f in ${START_FILES:-}; do IFS=: read -r src dst mode <<< "$f"; mkdir -p "$(dirname "$B/$dst")"; install -m "${mode:-0755}" "$src" "$B/$dst"; done
    for f in ${START_DATA:-}; do mkdir -p "$(dirname "$D/mnt/${f#*:}")"; cp "${f%%:*}" "$D/mnt/${f#*:}"; done
    if [ -n "${START_CONF:-}" ]; then
        # shellcheck disable=SC2059
        printf "$START_CONF\n" >> "$D/mnt/enginex/ui/settings.conf"
    fi
    for f in ${START_TOUCH:-}; do mkdir -p "$(dirname "$D/mnt/$f")"; touch "$D/mnt/$f"; done
    umount "$D/mnt"
    CG=/sys/fs/cgroup/enginex-start-$$.slice
    drop() {
        [ -d "$CG" ] || return 0
        echo 1 > "$CG/cgroup.kill" 2>/dev/null || :
        local d
        for _ in $(seq 100); do grep -q '^populated 0' "$CG/cgroup.events" 2>/dev/null && break; sleep 0.1; done
        for d in $(find "$CG" -mindepth 1 -type d | sort -r) "$CG"; do rmdir "$d" 2>/dev/null || echo "cgroup $d not removed" >&2; done
    }
    trap 'drop; mountpoint -q "$D/mnt" && umount "$D/mnt" || :' EXIT; trap 'exit 130' INT; trap 'exit 143' TERM
    mkdir "$CG"
    [ -z "${START_CPU:-}" ] || echo "$((START_CPU * 1000)) 100000" > "$CG/cpu.max"
    ( echo "$BASHPID" > "$CG/cgroup.procs"; exec unshare -m -n -p -f -C --kill-child bash "$0" "$W" --inner "$NAME" ) > "$D/inner.log" 2>&1 &
    child=$!
    start=$(date +%s.%N)
    t0=$SECONDS
    while kill -0 "$child" 2>/dev/null; do
        [ ! -f "$D/end" ] || break
        if [ -n "${START_CUT:-}" ] && awk -v a="$start" -v b="$(date +%s.%N)" -v c="$START_CUT" 'BEGIN{exit !(b-a>=c)}'; then echo "plug pulled $START_CUT s after the start" > "$D/end"; break; fi
        [ $((SECONDS - t0)) -lt $((${START_SECONDS:-90} + 20)) ] || { echo "no end within the time" > "$D/end"; break; }
        sleep 0.05
    done
    drop; wait "$child" 2>/dev/null || :
    echo "$NAME: $(cat "$D/end" 2>/dev/null || echo 'the unit ended by itself')"
    cp --sparse=always "$D/data.img" "$D/after.img"
    e2fsck -fy "$D/after.img" > "$D/e2fsck.txt" 2>&1 || :
    mount -o loop,ro "$D/after.img" "$D/mnt"
    (cd "$D/mnt" && find . -type f ! -path './enginex/bundle/*' -print0 | sort -z | xargs -0 sha256sum 2>/dev/null) > "$D/data.sha256" || : # what Engine encrypts (Offline Streaming) cannot be read here
    python3 -I "$HERE/gen2_start_tool.py" check-data "$D/mnt" > "$D/data-check.txt" 2>&1 || echo "$NAME: /data: $(tail -1 "$D/data-check.txt")"
    umount "$D/mnt"; rm -f "$D/after.img"
    python3 -I "$HERE/gen2_start_tool.py" events "$D/journal.txt" | tee "$D/events.txt"
    exit 0
fi

# --- inside the name spaces: prepare the root, then become the unit's systemd ---
mount --make-rprivate /
ip link set lo up
unit_root "$D/data.img"
mount -t cgroup2 none "$R/sys/fs/cgroup"
if [ -n "$GEN1" ] && [ -n "${START_REPO:-}" ]; then install -m 0755 "$START_REPO/rootfs-overlay/etc/enginex/engine-ui-guard" "$R/etc/enginex/engine-ui-guard"; fi
for f in ${START_ROOT:-}; do IFS=: read -r src dst mode <<< "$f"; mkdir -p "$(dirname "$R$dst")"; install -m "${mode:-0644}" "$src" "$R$dst"; done
mkdir -p "$R/run/systemd"; echo enginex-sandbox > "$R/run/systemd/container"
python3 -I -c 'import uuid; print(uuid.uuid4())' > "$D/boot-id"
mount --bind "$D/boot-id" "$R/proc/sys/kernel/random/boot_id"
printf '5406c0ffee5406c0ffee5406c0ffee54\n' > "$R/etc/machine-id"
E=$R/etc/systemd/system
for u in systemd-udevd.service systemd-udevd-control.socket systemd-udevd-kernel.socket systemd-udev-trigger.service systemd-udev-settle.service \
         systemd-modules-load.service systemd-sysctl.service systemd-binfmt.service proc-sys-fs-binfmt_misc.automount proc-sys-fs-binfmt_misc.mount \
         systemd-random-seed.service systemd-remount-fs.service systemd-hwdb-update.service kmod-static-nodes.service systemd-timesyncd.service \
         systemd-networkd.service systemd-networkd.socket systemd-networkd-wait-online.service systemd-network-generator.service systemd-resolved.service \
         systemd-tmpfiles-setup-dev.service systemd-tmpfiles-setup-dev-early.service systemd-userdbd.socket connman.service bluetooth.service avahi-daemon.service avahi-daemon.socket \
         wpa_supplicant.service sshd.socket edisksd.service content.mount factory.mount secure\\x2dmedia.mount media.mount media-az01\\x2dinternal.mount \
         sys-kernel-debug.mount sys-kernel-config.mount sys-kernel-tracing.mount sys-fs-fuse-connections.mount dev-hugepages.mount dev-mqueue.mount \
         serial-getty@ttyS2.service getty@tty1.service console-getty.service iptables.service ip6tables.service az01-reset-bootcount.timer az04-reset-bootcount.timer \
         az01-script-runner.service az01-usbsata-fixer.service az0x-info.service az0x-setup-hostname.service az0x-loadpin-trustpoints.service imb-hfsplus-rw.service run-postinsts.service \
         ldconfig.service touch-fw-update.service xmos-update.service emergency.target rescue.target; do
    ln -sf /dev/null "$E/$u"
done
# This name space already has /data, so data.mount finds it mounted and has nothing to format; the image's own var-lib.mount and the rest of
# local-fs.target run.
printf '[Unit]\nDescription=Sandbox: /data is there\nDefaultDependencies=no\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/true\n' > "$E/az0x-data-mkfs.service"
mkdir -p "$R/etc/systemd/journald.conf.d" "$E/engine.service.d"
printf '[Journal]\nStorage=volatile\nRateLimitIntervalSec=0\nRuntimeMaxUse=64M\n' > "$R/etc/systemd/journald.conf.d/zz-start.conf"
{ echo '[Service]'
  if [ -n "${START_KMS:-}" ]; then
      printf '{"device": "/dev/dri/%s", "hwcursor": false}\n' "${START_CARD:-card0}" > "$R/usr/Engine/enginex-sandbox-screen.json"
      for f in "$R"/usr/Engine/ScreenConfiguration/{Default,$BOARD}/ScreenConfiguration.json; do
          if [ ! -f "$f" ]; then continue; fi
          if [ -n "${START_PANEL:-}" ]; then sed -i -e 's/"name": "[A-Z0-9]*"/"name": "Virtual1"/' -e "0,/{/s//{ \"device\": \"\/dev\/dri\/${START_CARD:-card0}\", \"hwcursor\": false,/" "$f"
          else cp "$R/usr/Engine/enginex-sandbox-screen.json" "$f"; fi
      done
      echo "Environment=QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms LIBGL_ALWAYS_SOFTWARE=1 LP_NUM_THREADS=2 SCREEN_MODE=${START_MODE:-} SCREEN_PANEL=${START_PANEL:-}"
  else
      echo 'Environment=QT_QPA_PLATFORM=offscreen'
  fi
  [ -z "${START_HOLD:-}" ] || echo "ExecStartPre=/bin/sh -c 'until [ -e /tmp/sandbox-go ]; do sleep .05; done'"
  [ -z "${START_ENV:-}" ] || echo "Environment=$START_ENV"; } > "$E/engine.service.d/zz-sandbox.conf"
if [ -n "${START_SPLASH:-}" ]; then
    mkdir -p "$D/splash" "$D/upper/splash-up" "$D/upper/splash-work"
    mount -t overlay overlay -o "lowerdir=$(realpath "$START_SPLASH"),upperdir=$D/upper/splash-up,workdir=$D/upper/splash-work" "$D/splash"
    mkdir -p "$D"/splash/{proc,sys,dev,run}
    for n in proc sys dev run; do mount --rbind "$R/$n" "$D/splash/$n"; done
    install -m 0755 "$D/screen-format.so" "$D/splash/screen-format.so"
    chroot "$D/splash" /usr/bin/env LD_PRELOAD=/screen-format.so SCREEN_MODE="${START_MODE:-}" SCREEN_PANEL="${START_PANEL:-}" /usr/bin/az0x-splash --debug > "$D/splash.txt" 2>&1 &
    for _ in $(seq 100); do [ -S "$R/run/az0x-splash-control" ] && break; sleep 0.05; done
    sleep 0.3
fi
until_re=${START_UNTIL:-engine-ui-hook: .*packs/.*: [0-9]+ files}
(
    set +e
    sc() { timeout 20 chroot "$R" /usr/bin/env SYSTEMD_IGNORE_CHROOT=1 "$@"; }
    limit=$((SECONDS + ${START_SECONDS:-90})) after=
    [ -z "${START_INSIDE:-}" ] || R=$R D=$D bash "$START_INSIDE" > "$D/inside.log" 2>&1 &
    for _ in $(seq 300); do [ -S "$R/run/systemd/private" ] && break; sleep 0.05; done
    # The journal is written out all the time, so that a pulled plug leaves it.
    ( for _ in $(seq 400); do ls "$R"/run/log/journal/*/system.journal >/dev/null 2>&1 && break; sleep 0.05; done
      while :; do chroot "$R" journalctl --no-pager -o short-monotonic -f --no-tail >> "$D/journal.txt" 2>> "$D/journal.err"; sleep 0.5; done ) &
    while [ $SECONDS -lt "$limit" ]; do
        if [ -z "$after" ] && grep -aqE "$until_re" "$D/journal.txt" 2>/dev/null; then after=$(awk -v s="$(cut -d' ' -f1 /proc/uptime)" -v a="${START_AFTER:-2}" 'BEGIN{print s+a}'); fi
        if [ -n "$after" ] && awk -v s="$(cut -d' ' -f1 /proc/uptime)" -v a="$after" 'BEGIN{exit !(s>=a)}'; then echo "reached: $until_re" > "$D/end.new"; break; fi
        sleep 0.1
    done
    [ -f "$D/end.new" ] || echo "NOT reached in ${START_SECONDS:-90} s: $until_re" > "$D/end.new"
    sc systemctl status engine.service --no-pager > "$D/engine-status.txt" 2>&1
    sc systemctl --failed --no-pager > "$D/failed.txt" 2>&1
    cp "$R/tmp/sandbox-commands.txt" "$D/" 2>/dev/null
    ls -la "$R/run/enginex" "$R/run/enginex"/* > "$D/run-enginex.txt" 2>&1
    sleep 0.3; mv "$D/end.new" "$D/end"
) &
# As on a unit: "/" is read only, and what is written goes where the image's own units mount something.
mount -o remount,ro,bind "$R"
exec env -i container=enginex-sandbox PATH=/usr/sbin:/usr/bin:/sbin:/bin chroot "$R" /usr/lib/systemd/systemd --unit=multi-user.target --log-target=journal --log-level=info </dev/null >"$D/systemd.txt" 2>&1
