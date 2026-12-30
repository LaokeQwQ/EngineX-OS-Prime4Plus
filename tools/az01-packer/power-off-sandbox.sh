#!/usr/bin/env bash
# #508: does a DJ's internal drive come out of "Turn Off" marked clean?
#
# The deck's own systemd runs as PID 1 of a private PID, mount, network and cgroup namespace, chrooted into an
# unpacked rootfs under a tmpfs overlay. The internal SSD is an exFAT image file, mounted the way edisksd mounts
# it; /data is an ext4 image file. The stock engine.service, engine script and mount units run unchanged; Engine
# is a stand-in that holds the library open and writes to the drive until it is told to Turn Off (it then leaves
# the quit reason "Poweroff", as Engine does). With a second-generation image the EngineX package is installed
# and switched on by its own install.sh and boot-activate.sh, and a Wi-Fi Drop upload into the drive is running
# at the moment of the Turn Off. A hook in /usr/lib/systemd/system-shutdown/ runs after systemd-shutdown has
# unmounted everything, just before the power would go: the drive images are copied at that moment and checked.
#
# Usage (ARM build host, root, under `enginex-run sandbox`):
#   power-off-sandbox.sh <new dir> <rootfs.ext> <library fixture dir> <scenario> [gen2 Update.img]
# SUITE=<armhf enginex-suite> runs that build instead of the image's own.
# Scenarios: turnoff (Turn Off while a write goes on), idle (Turn Off with nothing writing), reboot (a restart
# while Engine runs), stubborn (a process that ignores SIGTERM sits on the drive), carried (the drive was
# already dirty before this boot), evening (idle, with the log of a long set to save and our service as slow as on a unit). Board: JC11S with a second-generation image or a PRIME 4+ rootfs, or
# BOARD=jp07. Prints OFF| lines; the console log stays in <dir>/console.txt.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private directory required}")
BOARD=${BOARD:-jc11s}

if [ "${2:-}" != --inner ]; then
    ROOTFS=$(realpath "${2:?rootfs required}") FIXTURE=$(realpath "${3:?library fixture directory required}")
    SCENARIO=${4:?scenario required} IMG=${5:-}
    [ -z "${SUITE:-}" ] || { SUITE=$(realpath "$SUITE"); export SUITE; }
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing directory $W" >&2; exit 1; }
    mkdir -p "$W/mnt"
    printf '%s\n' "$SCENARIO" > "$W/scenario"
    printf '%s\n' "$ROOTFS" > "$W/rootfs.path"
    truncate -s 4G "$W/ssd.img"; mkfs.exfat -L SSD "$W/ssd.img" >/dev/null
    truncate -s 1G "$W/data.img"; mkfs.ext4 -F -q "$W/data.img"
    mount -t exfat -o loop "$W/ssd.img" "$W/mnt"; cp -r "$FIXTURE/." "$W/mnt/"; umount "$W/mnt"
    if [ -n "$IMG" ]; then
        mkdir "$W/inst"; tail -c +129 "$IMG" | tar -xzf - -C "$W/inst"
    fi
    cat > "$W/standin.c" <<'C'
/* Engine stand-in: keeps the library open, writes to the drive, and on Turn Off leaves "Poweroff". */
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <unistd.h>
int main(void) {
    static char block[65536];
    prctl(PR_SET_NAME, "SceneGraph");
    memset(block, 'x', sizeof block);
    int db = -1, out = -1;
    for (int i = 0;; i++) {
        if (db < 0) db = open("/media/SSD/Engine Library/Database2/m.db", O_RDWR);
        if (out < 0 && db >= 0) { if (chdir("/media/SSD")) return 3; out = open("standin-session.bin", O_WRONLY | O_CREAT, 0644); }
        if (out >= 0 && access("/tmp/quiet", F_OK)) {
            if (write(out, block, sizeof block) < 0) return 4;
            if (lseek(out, 0, SEEK_CUR) > (8 << 20)) lseek(out, 0, SEEK_SET);
        }
        if (!access("/tmp/turnoff", F_OK)) {
            FILE *f = fopen("/tmp/engine-quit-reason", "w");
            if (f) { fputs("Poweroff", f); fclose(f); }
            return 0;
        }
        usleep(20000);
    }
}
C
    arm-linux-gnueabihf-gcc -O2 -static -o "$W/Engine" "$W/standin.c"
    cat > "$W/stubborn.c" <<'C'
/* Worst case: ignores SIGTERM and SIGHUP, stays on the drive with a file open for writing. */
#include <fcntl.h>
#include <signal.h>
#include <unistd.h>
int main(void) {
    signal(SIGTERM, SIG_IGN); signal(SIGHUP, SIG_IGN);
    if (chdir("/media/SSD")) return 3;
    int fd = open("stubborn.bin", O_WRONLY | O_CREAT, 0644);
    for (;;) { if (write(fd, "x", 1) < 0) return 4; if (lseek(fd, 0, SEEK_CUR) > 4096) lseek(fd, 0, SEEK_SET); usleep(10000); }
}
C
    arm-linux-gnueabihf-gcc -O2 -static -o "$W/stubborn" "$W/stubborn.c"
    head -c 67108864 /dev/urandom > "$W/upload.flac"
    CG=/sys/fs/cgroup/enginex-off-$$.slice
    child=
    drop() {
        [ -z "$child" ] || kill -TERM "$child" 2>/dev/null || :
        [ -d "$CG" ] || return 0
        if ! grep -q '^populated 0' "$CG/cgroup.events" 2>/dev/null; then
            echo 1 > "$CG/cgroup.kill" 2>/dev/null || :
            for _ in $(seq 100); do grep -q '^populated 0' "$CG/cgroup.events" 2>/dev/null && break; sleep 0.1; done
        fi
        local d
        for d in $(find "$CG" -mindepth 1 -type d | sort -r) "$CG"; do rmdir "$d" 2>/dev/null || echo "OFF|WARN|cgroup $d not removed|"; done
    }
    trap drop EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    mkdir "$CG"
    : > "$W/console.txt"
    # systemd writes its shutdown log to /dev/console only if that is a terminal. The reader stays outside the
    # namespace, so systemd-shutdown's final kill does not reach it.
    python3 -I - "$W/console.tty" "$W/console.txt" <<'PY' &
import os, sys, tty
master, slave = os.openpty()
tty.setraw(slave)
open(sys.argv[1], "w").write(os.ttyname(slave))
with open(sys.argv[2], "ab", buffering=0) as out:
    while True:
        out.write(os.read(master, 65536))
PY
    console=$!
    trap 'kill "$console" 2>/dev/null || :; drop' EXIT
    for _ in $(seq 100); do [ -s "$W/console.tty" ] && break; sleep 0.1; done
    ( echo "$BASHPID" > "$CG/cgroup.procs"; exec unshare -m -n -p -f -C --kill-child bash "$0" "$W" --inner ) > "$W/inner.log" 2>&1 &
    child=$!
    # The power-off moment: the hook has run and waits. What is on the images now is what the drive keeps.
    for _ in $(seq 3000); do
        grep -q '^PROBE done' "$W/console.txt" 2>/dev/null && break
        grep -q '^STEP FAIL' "$W/inner.log" 2>/dev/null && { sleep 2; break; }
        kill -0 "$child" 2>/dev/null || break
        sleep 0.1
    done
    if grep -q '^PROBE done' "$W/console.txt"; then
        cp --sparse=always "$W/ssd.img" "$W/ssd-at-off.img"
        cp --sparse=always "$W/data.img" "$W/data-at-off.img"
        took=$(awk -v a="$(cat "$W/off-start")" '{printf "%.1f", $1-a}' /proc/uptime)
        sleep 8
    fi
    echo 1 > "$CG/cgroup.kill" 2>/dev/null || :
    wait "$child" 2>/dev/null || :
    child=
    # VolumeFlags bit 1 (byte 106 of the exFAT boot sector) is VolumeDirty.
    dirty() { python3 -I -c 'import sys; f=open(sys.argv[1],"rb"); f.seek(106); print((f.read(1)[0]>>1)&1)' "$1"; }
    say() { echo "OFF|$SCENARIO|$*"; }
    sed -n 's/^STEP /OFF|'"$SCENARIO"'|/p' "$W/inner.log"
    if [ ! -f "$W/ssd-at-off.img" ]; then say "FAIL the deck never reached the power-off hook"; tail -n 30 "$W/inner.log"; tail -n 30 "$W/console.txt"; exit 1; fi
    grep '^PROBE ' "$W/console.txt" | sed 's/^/OFF|'"$SCENARIO"'|/'
    say "power-off hook reached $took s after the Turn Off"
    say "power-off: SSD VolumeDirty=$(dirty "$W/ssd-at-off.img")"
    say "power-off: fsck.exfat -n: $(fsck.exfat -n "$W/ssd-at-off.img" 2>&1 | tail -1)"
    say "power-off: /data needs_recovery=$(dumpe2fs -h "$W/data-at-off.img" 2>/dev/null | grep -c needs_recovery), fsck.ext4 -fn rc=$(e2fsck -fn "$W/data-at-off.img" >"$W/e2fsck.txt" 2>&1; echo $?)"
    # What the next boot's kernel says about the drive as it was left.
    cp --sparse=always "$W/ssd-at-off.img" "$W/next.img"
    loop=$(losetup -f --show "$W/next.img")
    lines() { dmesg | grep -c "exFAT-fs (${loop##*/}): Volume was not properly unmounted" || :; }
    before=$(lines)
    mount -t exfat -o ro "$loop" "$W/mnt"
    say "upload temporary files left on the drive: $(find "$W/mnt" -name '.wifi-drop-*.part' -printf '%s bytes ' | grep . || echo none)"
    umount "$W/mnt"
    say "next boot: kernel 'not properly unmounted' lines for this drive: $(($(lines) - before))"
    losetup -d "$loop"
    if [ "$(dirty "$W/ssd-at-off.img")" = 1 ]; then
        fsck.exfat -p "$W/next.img" >"$W/fsck-repair.txt" 2>&1 || :
        say "after fsck.exfat -p on a computer: VolumeDirty=$(dirty "$W/next.img")"
    fi
    grep -E '(enginex-)?stream-sync.service: (Main process exited|Failed with)' "$W/console.txt" | sed 's/\x1b\[[0-9;]*m//g' | head -2 | sed 's/^/OFF|'"$SCENARIO"'|console: /' || :
    grep -iE 'Failed unmounting|Failed to unmount|target is busy|Killing process|still around|timed out' "$W/console.txt" | head -12 | sed 's/^/OFF|'"$SCENARIO"'|console: /' || :
    exit 0
fi

# --- inside the namespaces: prepare the root, then become the deck's systemd (PID 1 of this namespace) ---
SCENARIO=$(cat "$W/scenario") ROOTFS=$(cat "$W/rootfs.path")
mount --make-rprivate /
ip link set lo up
L=$W/lower R=$W/root U=$W/upper
mkdir -p "$L" "$R" "$U"
mount -o loop,ro,noload "$ROOTFS" "$L"
mount -t tmpfs tmpfs "$U"
mkdir -p "$U/up" "$U/work"
mount -t overlay overlay -o "lowerdir=$L,upperdir=$U/up,workdir=$U/work" "$R"
mount -t proc proc "$R/proc"
# Nothing of the host's kernel settings, swap or SysRq is reachable from the deck's PID 1.
: > "$W/empty"
mount --bind "$R/proc/sys" "$R/proc/sys"; mount -o remount,ro,bind "$R/proc/sys"
mount --bind "$W/empty" "$R/proc/swaps"
[ ! -e "$R/proc/sysrq-trigger" ] || mount --bind "$W/empty" "$R/proc/sysrq-trigger"
mount -t tmpfs tmpfs "$R/proc/irq"
mount -t tmpfs tmpfs "$R/sys"
mkdir -p "$R/sys/fs/cgroup" "$R/sys/firmware/devicetree/base/chosen" "$R/sys/devices/system/cpu"
mount -t cgroup2 none "$R/sys/fs/cgroup"
printf '%s' "${BOARD^^}" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,%s\0inmusic,az01\0rockchip,rk3288\0' "$BOARD" > "$R/sys/firmware/devicetree/base/compatible"
printf 'enginex-off\n' > "$R/sys/firmware/devicetree/base/serial-number"
printf '1\n' > "$R/sys/firmware/devicetree/base/inmusic,az01-pcb-rev"
printf 'r1\n' > "$R/sys/firmware/devicetree/base/inmusic,az01-pcb-suffix"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
mount -t tmpfs tmpfs "$R/dev"
for n in null zero full random urandom tty; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
mkdir -p "$R/dev/shm" "$R/dev/pts"
mount -t tmpfs tmpfs "$R/dev/shm"
touch "$R/dev/console"; mount --bind "$(cat "$W/console.tty")" "$R/dev/console"
mount -t tmpfs tmpfs "$R/run"
mkdir -p "$R/run/systemd"; echo enginex-sandbox > "$R/run/systemd/container"
mount -o loop "$W/data.img" "$R/data"
# The stock /var/lib lives on /data (var-lib.mount).
mkdir -p "$R/data/system/var/overlay/lib" "$R/data/enginex-test"
mount -t tmpfs tmpfs "$R/media"
mkdir -p "$R/media/SSD" "$R/media/az01-internal"
mount -t exfat -o loop,nosuid,nodev,noatime,iocharset=utf8 "$W/ssd.img" "$R/media/SSD"
python3 -I -c 'import uuid; print(uuid.uuid4())' > "$W/boot-id"
mount --bind "$W/boot-id" "$R/proc/sys/kernel/random/boot_id"
printf '5080c0ffee508c0ffee508c0ffee5080\n' > "$R/etc/machine-id"
# The real Engine for the package's build check; the stand-in runs in its place.
mkdir -p "$R/usr/local/lib/enginex-test"
cp "$R/usr/Engine/Engine" "$R/usr/local/lib/enginex-test/Engine.stock"
install -m 0755 "$W/Engine" "$R/usr/Engine/Engine"
install -m 0755 "$W/stubborn" "$R/usr/local/lib/enginex-test/stubborn"
# The engine script sources this one, so it must not exit.
printf 'true\n' > "$R/usr/Engine/Scripts/setup-screenrotation.sh"
for f in /usr/Engine/Scripts/setup-prerequisites.sh /usr/Engine/Scripts/encrypt-fs.sh \
         /usr/Engine/Scripts/cleanup-"${BOARD^^}".sh /usr/bin/az01-ethernet-speed /usr/sbin/az01-update \
         /usr/bin/planck-remote-screen /usr/bin/az01-usbmux-switch /usr/bin/amidi; do
    [ -e "$R$f" ] || [ -L "$R$f" ] || continue
    rm -f "$R$f"; printf '#!/bin/sh\nexit 0\n' > "$R$f"; chmod 0755 "$R$f"
done
# A first-generation image unpacks its suite from this archive to /data at the first start.
if [ -n "${SUITE:-}" ] && [ -f "$R/usr/share/enginex/enginex-suite.xz" ]; then
    rm -f "$R/usr/share/enginex/enginex-suite.xz"
    gzip -1 -c "$SUITE" > "$R/usr/share/enginex/enginex-suite.gz"
fi
E=$R/etc/systemd/system
mkdir -p "$E" "$R/etc/systemd/system.conf.d" "$R/usr/lib/systemd/system-shutdown"
# Hardware and host-wide units; none of them holds a drive.
for u in systemd-udevd.service systemd-udevd-control.socket systemd-udevd-kernel.socket systemd-udev-trigger.service \
         systemd-udev-settle.service systemd-modules-load.service systemd-sysctl.service systemd-binfmt.service \
         proc-sys-fs-binfmt_misc.automount proc-sys-fs-binfmt_misc.mount systemd-random-seed.service systemd-remount-fs.service \
         systemd-hwdb-update.service kmod-static-nodes.service systemd-timesyncd.service systemd-networkd.service \
         systemd-networkd.socket systemd-resolved.service systemd-tmpfiles-setup-dev.service systemd-tmpfiles-setup-dev-early.service \
         connman.service bluetooth.service wpa_supplicant.service sshd.socket az0x-data-mkfs.service edisksd.service \
         sys-kernel-debug.mount sys-kernel-config.mount sys-kernel-tracing.mount sys-fs-fuse-connections.mount \
         dev-hugepages.mount dev-mqueue.mount serial-getty@ttyS2.service getty@tty1.service console-getty.service \
         touch-fw-update.service xmos-update.service emergency.target rescue.target enginex-prepare.service \
         enginex-sd-highspeed.service enginex-sc6000-touch.service enginex-start-film.service; do
    ln -sf /dev/null "$E/$u"
done
mkdir -p "$R/etc/systemd/journald.conf.d"
printf '[Journal]\nStorage=volatile\nRateLimitIntervalSec=0\nRuntimeMaxUse=64M\n' > "$R/etc/systemd/journald.conf.d/zz-off.conf"
printf '[Manager]\nLogTarget=console\nLogLevel=info\nShowStatus=no\n' > "$R/etc/systemd/system.conf.d/zz-off.conf"
cat > "$E/enginex-off.target" <<'EOF'
[Unit]
Description=#508 power-off sandbox
Requires=basic.target
After=basic.target
Wants=local-fs.target dbus.service engine.service
EOF
# A JP07 image starts its services through multi-user.target.wants; keep those that exist.
if [ -e "$R/etc/systemd/system/stream-sync.service" ]; then
    printf 'Wants=stream-sync.service rb-bridge.service engine-guardian.service\n' >> "$E/enginex-off.target"
fi
cat > "$R/usr/lib/systemd/system-shutdown/zz-enginex-probe" <<'EOF'
#!/bin/sh
exec >> /dev/console 2>&1
echo "PROBE verb=$1"
grep -E ' /media/| /data ' /proc/mounts | while read -r src dir type opts rest; do echo "PROBE still mounted: $dir $type ${opts%%,*}"; done
echo "PROBE done"
sleep 6
EOF
chmod 0755 "$R/usr/lib/systemd/system-shutdown/zz-enginex-probe"
if [ "$SCENARIO" = carried ]; then
    umount "$R/media/SSD"
    python3 -I -c 'import sys; f=open(sys.argv[1],"r+b"); f.seek(106); b=f.read(1)[0]; f.seek(106); f.write(bytes([b|2]))' "$W/ssd.img"
    mount -t exfat -o loop,nosuid,nodev,noatime,iocharset=utf8 "$W/ssd.img" "$R/media/SSD"
    loop=$(findmnt -n -o SOURCE "$R/media/SSD")
    echo "STEP set VolumeDirty on the drive before this boot; kernel lines at mount: $(dmesg | grep -c "exFAT-fs (${loop##*/}): Volume was not properly unmounted" || :)"
fi
# The steps, from a process of this namespace (it outlives the exec below: PID 1 adopts it).
(
    set +e
    say() { echo "STEP $*"; }
    die() {
        timeout 20 chroot "$R" journalctl -b --no-pager -u engine.service -u enginex-stream-sync.service -u stream-sync.service 2>&1 | tail -25
        timeout 20 chroot "$R" systemctl --failed --no-pager 2>&1 | head -12
        say "FAIL $*"; exit 1
    }
    sc() { timeout 90 chroot "$R" /usr/bin/env SYSTEMD_IGNORE_CHROOT=1 systemctl "$@"; }
    for _ in $(seq 300); do [ -S "$R/run/systemd/private" ] && break; sleep 0.1; done
    for _ in $(seq 600); do sc is-active --quiet engine.service && break; sleep 0.1; done
    sc is-active --quiet engine.service || die "engine.service did not start"
    if [ -d "$W/inst" ]; then
        mkdir -p "$R/tmp/inst"; cp -a "$W/inst/." "$R/tmp/inst/"
        run() { timeout 300 chroot "$R" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/tmp ENGINEX_ENGINE_BIN=/usr/local/lib/enginex-test/Engine.stock /bin/sh "$@"; }
        run "/tmp/inst/$(ls "$W/inst")/install.sh" > "$W/install.log" 2>&1 || die "install.sh: $(tail -3 "$W/install.log")"
        [ -z "${SUITE:-}" ] || install -m 0755 "$SUITE" "$R/data/enginex/bundle/bin/enginex-suite"
        run /data/enginex/bundle/boot-activate.sh > "$W/activate.log" 2>&1 || die "boot-activate.sh: $(tail -3 "$W/activate.log")"
        sc daemon-reload; sc restart engine.service || die "engine.service did not restart with the EngineX drop-in"
        sc start enginex-stream-sync.service engine-guardian.service
        say "EngineX units active: $(for u in enginex-stream-sync engine-guardian; do echo -n "$u=$(sc is-active $u.service) "; done)"
    elif sc cat stream-sync.service >/dev/null 2>&1; then
        sc start stream-sync.service
        say "EngineX units active: $(for u in stream-sync rb-bridge engine-guardian; do echo -n "$u=$(sc is-active $u.service) "; done)"
    fi
    for _ in $(seq 300); do [ -f "$R/media/SSD/standin-session.bin" ] && break; sleep 0.1; done
    [ -f "$R/media/SSD/standin-session.bin" ] || die "the stand-in Engine never wrote to the drive"
    tokenfile=$R/data/enginex/state/access-token
    if [ -s "$tokenfile" ] && [ "$SCENARIO" != idle ] && [ "$SCENARIO" != carried ] && [ "$SCENARIO" != evening ]; then
        for _ in $(seq 300); do grep -q ':1F90 00000000:0000 0A' "$R/proc/net/tcp" 2>/dev/null && break; sleep 0.1; done
        curl -sS --limit-rate 1M -H "Authorization: Bearer $(cat "$tokenfile")" -F "file=@$W/upload.flac" \
            "http://127.0.0.1:8080/api/drop?drive=SSD" > "$W/upload.out" 2>&1 &
        sleep 6
        kill -0 $! 2>/dev/null && say "a Wi-Fi Drop upload into the drive is running: $(du -sk "$R/media/SSD/Wi-Fi Drop" 2>/dev/null | cut -f1) KiB written" || say "upload ended early: $(head -c 200 "$W/upload.out")"
    fi
    [ "$SCENARIO" != stubborn ] || sc_run=$(timeout 30 chroot "$R" /usr/bin/env SYSTEMD_IGNORE_CHROOT=1 systemd-run --unit=zz-stubborn /usr/local/lib/enginex-test/stubborn 2>&1)
    if [ "$SCENARIO" = idle ] || [ "$SCENARIO" = carried ] || [ "$SCENARIO" = evening ]; then touch "$R/tmp/quiet"; sleep 7; fi
    if [ "$SCENARIO" = evening ]; then
        for u in enginex-stream-sync stream-sync; do sc set-property --runtime $u.service CPUQuota=25% 2>/dev/null; done
        awk 'BEGIN { for (i = 0; i < 40000; i++) printf "Info [Track] deck %d loaded song %d of the set, %d ms\n", i % 4 + 1, i, i * 7 % 900 }' |
            timeout 60 chroot "$R" systemd-cat -t engine
        say "lines in the log: $(timeout 60 chroot "$R" journalctl -b --no-pager -q 2>/dev/null | wc -l)"
    fi
    sleep 2
    # Who has something on the drive at the moment of the Turn Off.
    say "holding the drive: $(for p in /proc/[0-9]*; do
        for l in "$p/cwd" "$p"/fd/*; do case $(readlink "$l" 2>/dev/null) in "$R"/media/SSD*|/media/SSD*) tr -d '\0' < "$p/comm" | tr '\n' ' '; break ;; esac; done
    done | tr ' ' '\n' | sort | uniq -c | tr '\n' ' ')"
    say "while running (a pulled cord now): VolumeDirty=$(python3 -I -c 'import sys; f=open(sys.argv[1],"rb"); f.seek(106); print((f.read(1)[0]>>1)&1)' "$W/ssd.img")"
    t0=$(cut -d' ' -f1 /proc/uptime)
    echo "$t0" > "$W/off-start"
    if [ "$SCENARIO" = reboot ]; then sc reboot --no-block; say "systemctl reboot"; else touch "$R/tmp/turnoff"; say "Turn Off (Engine quits with reason Poweroff)"; fi
    # The screen is dark as soon as Engine is gone. A card taken out before the drive is let go is taken out of a unit that has it open.
    dark=
    while grep -q " $R/media/SSD " /proc/self/mounts; do
        [ -n "$dark" ] || pgrep -x SceneGraph >/dev/null || dark=$(cut -d' ' -f1 /proc/uptime)
        sleep 0.02
    done
    say "the drive is let go $(awk -v a="$t0" -v d="${dark:-$t0}" '{printf "%.2f s after the Turn Off, %.2f s after Engine ended", $1-a, $1-d}' /proc/uptime)"
) &
exec env container=enginex-sandbox SYSTEMD_LOG_TARGET=console chroot "$R" /usr/lib/systemd/systemd --unit=enginex-off.target --log-target=console --log-level=info </dev/null >"$R/dev/console" 2>&1
