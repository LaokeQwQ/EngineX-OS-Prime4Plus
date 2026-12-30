#!/bin/bash
# #451 log copies at deck speed, real Engine, sandbox only (native ARM build host; never a deck). For each board:
#   boot 1: the board's own systemd-journald (a RAM journal, as on the deck), the real Engine through this tree's
#           engine-ui-guard and this tree's stream-sync, held to one deck core by cgroup v2 cpu.max (with the
#           journalctl it starts). In the first two minutes a long session's lines are replayed into the journal
#           (real deck log downloads, Engine's own column format): LOGCOPY_LINES (30,000) Engine lines and
#           some edisksd and stream-sync lines. The copy at 2 minutes is timed against its 30 s budget. At 3
#           minutes the boot stops cleanly in systemctl's order (Engine's unit, then stream-sync's, each
#           SIGTERM to every process of the unit and a wait until the unit is empty), and the copy at the stop
#           is timed against its 5 s budget.
#   boot 2: a new boot id, journald and stream-sync again on the same /data; the log download must show
#           "Previous boot" with boot 1's last lines.
# Each boot runs in a cgroup of its own, /sys/fs/cgroup/enginex-logcopy-<pid>-<board>-<boot>.slice, with
# init.scope and system.slice/<unit> under it: journald names the lines after the unit, as on a deck. The
# cgroups go with the boot.
#   bash tools/az01-packer/log-copy-sandbox.sh <new-private-dir> <download.txt ...> -- [BOARD ...]   (JP07 JP21)
#   LOGCOPY_CPU: stream-sync's quota in % of one host core (default 18, the deck-speed proxy; 0 = none).
#   LOGCOPY_CALIBRATE=1: first time, under the same quota, the deck-measured key derivation of the
#   rekordbox bridge (PBKDF2-SHA512, 256,000 rounds: 5.8-5.9 s on a first-generation deck).
#   JP07 needs CRASHLOG_JP07_IMG (or <lab>/release-5.4.0.4/), as crash-log-sandbox.sh.
# Run it under the build host's `enginex-run sandbox` slot; it takes no lock itself.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
LAB=$ENGINEX_LAB
W=$(realpath -m "${1:?new private sandbox directory required}")
TOKEN=sandbox-logcopy-451
CPU=${LOGCOPY_CPU:-18}

kind_of() {
    case "$1" in
        JP07) echo gen1 stream-sync.service ;;
        JP21) echo gen2 enginex-stream-sync.service ;;
        *) echo "unsupported board $1" >&2; return 1 ;;
    esac
}

# The boot's cgroups (outside the boot's namespaces, so cpu.max can be set): the boot's processes start in
# init.scope; journald takes its parent as the root, so engine.service and the rest keep the deck's names.
# Every cgroup this run makes is listed first and removed at its exit, however the run ends (an EXIT,
# INT or TERM trap), so none is left on the host.
CGROUPS=()
make_cgroups() {
    local cg=$1 unit=$2
    CGROUPS+=("$cg")
    mkdir -p "$cg/init.scope"
    for u in systemd-journald.service engine.service edisksd.service "$unit"; do mkdir -p "$cg/system.slice/$u"; done
    if [ "$CPU" != 0 ]; then
        echo +cpu > "$cg/cgroup.subtree_control"
        echo +cpu > "$cg/system.slice/cgroup.subtree_control"
        echo "$((CPU * 1000)) 100000" > "$cg/system.slice/$unit/cpu.max"
    fi
}
drop_cgroups() {
    local cg=$1 d i
    [ -d "$cg" ] || return 0
    # What an interrupted boot left in it goes first (only this run's processes are in it), so the tree empties.
    if ! grep -q '^populated 0' "$cg/cgroup.events" 2>/dev/null; then
        if [ -e "$cg/cgroup.kill" ]; then
            echo 1 > "$cg/cgroup.kill" 2>/dev/null || :
        else
            for d in $(find "$cg" -name cgroup.procs); do while read -r i; do kill -KILL "$i" 2>/dev/null || :; done < "$d"; done
        fi
        for i in $(seq 100); do grep -q '^populated 0' "$cg/cgroup.events" 2>/dev/null && break; sleep 0.1; done
    fi
    grep -q '^populated 0' "$cg/cgroup.events" 2>/dev/null || echo "LOGCOPY WARN|cgroup $cg still has processes|"
    for d in $(find "$cg" -mindepth 1 -type d | sort -r) "$cg"; do rmdir "$d" 2>/dev/null || echo "LOGCOPY WARN|cgroup $d not removed|"; done
}
drop_all_cgroups() {
    local cg
    [ -z "${child:-}" ] || kill -TERM "$child" 2>/dev/null || :
    for cg in "${CGROUPS[@]}"; do drop_cgroups "$cg"; done
    CGROUPS=()
    for cg in /sys/fs/cgroup/enginex-logcopy-$$-*; do
        [ -e "$cg" ] && echo "LOGCOPY FAIL|cgroup $cg left on the host|"
    done
    return 0
}
# Scratch is deleted only when nothing is mounted under it, and never across a file system boundary.
remove_scratch() {
    local d=$1
    if findmnt -rn -o TARGET | awk -v d="$d" 'index($0, d) == 1 && (length($0) == length(d) || substr($0, length(d) + 1, 1) == "/") { f = 1 } END { exit !f }'; then
        echo "LOGCOPY FAIL|something is still mounted under $d; not deleted|"
        exit 1
    fi
    rm -rf --one-file-system -- "$d"
}

if [ "${2:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    child=
    trap drop_all_cgroups EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    shift
    sources=()
    while [ "$#" -gt 0 ] && [ "$1" != -- ]; do sources+=("$(realpath "$1")"); shift; done
    [ "${1:-}" = -- ] && shift
    boards=("$@")
    [ "${#boards[@]}" -gt 0 ] || boards=(JP07 JP21)
    [ "${#sources[@]}" -gt 0 ] || { echo 'real deck log downloads required' >&2; exit 2; }
    mkdir -p "$W/sources"
    cp "${sources[@]}" "$W/sources/"
    (cd "$REPO" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -o "$W/enginex-suite" ./cmd/enginex-suite)
    arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    if [ "${LOGCOPY_CALIBRATE:-0}" = 1 ]; then
        # The deck-measured workload, built as the deck's suite is (armhf): PBKDF2-SHA512, 256,000 rounds, plus 2.
        mkdir -p "$W/calib"
        cat > "$W/calib/main.go" <<'GO'
package main

import (
	"crypto/pbkdf2"
	"crypto/sha512"
	"fmt"
	"time"
)

func main() {
	salt := make([]byte, 16)
	start := time.Now()
	enc, _ := pbkdf2.Key(sha512.New, "rekordbox-deck-speed", salt, 256000, 32)
	pbkdf2.Key(sha512.New, string(enc), salt, 2, 32)
	fmt.Printf("%.2f\n", time.Since(start).Seconds())
}
GO
        printf 'module calib\n\ngo 1.24\n' > "$W/calib/go.mod"
        (cd "$W/calib" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o calib .)
        cg=/sys/fs/cgroup/enginex-logcopy-$$-calib.slice
        CGROUPS+=("$cg")
        mkdir -p "$cg"
        [ "$CPU" = 0 ] || echo "$((CPU * 1000)) 100000" > "$cg/cpu.max"
        for i in 1 2 3; do
            t=$( (echo "$BASHPID" > "$cg/cgroup.procs"; exec "$W/calib/calib") )
            echo "LOGCOPY CALIBRATION|cpu.max $((CPU * 1000)) 100000|PBKDF2-SHA512 256,000 rounds (armhf) $t s; a deck: 5.8-5.9 s|"
        done
        drop_cgroups "$cg"
    fi
    fail=0
    for board in "${boards[@]}"; do
        read -r kind unit < <(kind_of "$board")
        B=$W/$board
        mkdir -p "$B/data"
        case "$board" in
            JP07)
                img=${CRASHLOG_JP07_IMG:-$LAB/release-5.4.0.4/SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img}
                python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$img" --output "$B/image" > "$B/unpack.json"
                grep -q '"verified": true' "$B/unpack.json" || { echo "LOGCOPY FAIL|$board|image not verified|"; exit 1; }
                mv "$B/image/rootfs.ext2" "$B/rootfs.ext2"; remove_scratch "$B/image"
                ;;
            JP21)
                python3 - "$REPO" "$LAB/fw-5.4.0/SCLIVE4-5.4.0-Update.img" "$B/rootfs.ext2" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
payload = b[r['offset']:r['offset']+r['size']]
out.write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
                ;;
        esac
        ok=1
        for boot in 1 2; do
            cg=/sys/fs/cgroup/enginex-logcopy-$$-$board-$boot.slice
            make_cgroups "$cg" "$unit"
            # In the background, so that an INT or TERM is handled at once (the trap ends the boot and its cgroups).
            ( echo "$BASHPID" > "$cg/init.scope/cgroup.procs"; exec unshare -m -n -p -f --kill-child bash "$0" "$W" --inner "$board" "$boot" "$cg" ) &
            child=$!
            wait "$child" || ok=0
            child=
            drop_cgroups "$cg"
            [ "$ok" = 1 ] || break
        done
        if [ "$ok" = 1 ]; then
            python3 -I "$REPO/tools/az01-packer/log-copy-sandbox-check.py" "$B" "$unit" || ok=0
        fi
        [ "$ok" = 1 ] || fail=1
    done
    [ "$fail" = 0 ] && echo "LOGCOPY RESULT|PASS|${boards[*]}|" || echo "LOGCOPY RESULT|FAIL|${boards[*]}|"
    exit "$fail"
fi

# --- one boot, inside unshare -m -n -p -f (this shell is PID 1 of the boot, in <cgroup>/init.scope) ---
board=${3:?board} boot=${4:?boot} CG=${5:?cgroup}
read -r kind unit < <(kind_of "$board")
B=$W/$board
R=$B/root$boot
T=$B/timeline-$boot.txt
mkdir -p "$R"
mount --make-rprivate /
ip link set lo up
mount -o loop,ro "$B/rootfs.ext2" "$R"
for d in tmp run dev sys; do mount -t tmpfs tmpfs "$R/$d"; done
# journald finds its cgroup root (the boot's slice) here; read-only, so nothing in the boot changes the host's cgroups.
mkdir -p "$R/sys/fs/cgroup"
mount -t cgroup2 -o ro,nosuid,nodev,noexec none "$R/sys/fs/cgroup"
if [ -d "$R/var/volatile" ]; then
    mount -t tmpfs tmpfs "$R/var/volatile"
    mkdir -p "$R/var/volatile/log" "$R/var/volatile/tmp" "$R/var/volatile/cache"
fi
mount --bind "$B/data" "$R/data"
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" \
    "$R/run/systemd/journal" "$R/tmp/home" "$R/tmp/enginex"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=$(echo "$board" | tr A-Z a-z)
printf '%s\0' "$board" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
case $kind in
    gen1) printf "inmusic,%s\0rockchip,rk3288\0" "$lower" > "$R/sys/firmware/devicetree/base/compatible" ;;
    gen2) printf "inmusic,%s\0inmusic,az05\0rockchip,rk3288\0" "$lower" > "$R/sys/firmware/devicetree/base/compatible" ;;
esac
mount -t proc proc "$R/proc"
python3 -I -c 'import uuid; print(uuid.uuid4())' > "$B/boot-id-$boot"
mount --bind "$B/boot-id-$boot" "$R/proc/sys/kernel/random/boot_id"
if [ -e "$R/etc/machine-id" ]; then
    printf '5404c0ffee451c0ffee451c0ffee4510\n' > "$B/machine-id"
    mount --bind "$B/machine-id" "$R/etc/machine-id"
fi
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$B/interrupts"
mount --bind "$B/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"; printf 'f\n' > "$R/proc/irq/41/smp_affinity"; printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"
cp "$W/enginex-suite" "$REPO/rootfs-overlay/etc/enginex/engine-ui-guard" "$REPO/rootfs-overlay/usr/libexec/enginex-migration" \
    "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$W/identity.so" "$R/tmp/enginex/"
journald=/lib/systemd/systemd-journald; [ -x "$R$journald" ] || journald=/usr/lib/systemd/systemd-journald
env_base=(/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home)
in_unit() { local u=$1; shift; ( echo "$BASHPID" > "$CG/system.slice/$u/cgroup.procs"; exec chroot "$R" "$@" ); }
event() { printf '%.3f %s\n' "$(date +%s.%N)" "$*" >> "$T"; }
# systemctl stop: SIGTERM to every process of the unit, then wait until the unit is empty.
stop_unit() {
    local u=$1 p
    event "stop $u"
    for p in $(cat "$CG/system.slice/$u/cgroup.procs"); do [ "$p" != 0 ] && kill -TERM "$p" 2>/dev/null || :; done
    for _ in $(seq 900); do [ -z "$(tr -d '0\n' < "$CG/system.slice/$u/cgroup.procs")" ] && break; sleep 0.1; done
    event "stopped $u"
}

in_unit systemd-journald.service "$journald" > "$B/journald-$boot.log" 2>&1 &
for _ in $(seq 100); do [ -S "$R/run/systemd/journal/stdout" ] && break; sleep 0.1; done
[ -S "$R/run/systemd/journal/stdout" ] || { echo "LOGCOPY FAIL|$board|boot $boot: journald did not start|"; exit 1; }
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$B/dbus-$boot.log" 2>&1 || :
state=$B/data/enginex/state
mkdir -p "$state"
python3 -I "$REPO/tools/az01-packer/log-copy-monitor.py" "$R" "$state" "$T" &
event "boot $boot"
in_unit "$unit" "${env_base[@]}" systemd-cat -t stream-sync /tmp/enginex/enginex-suite stream-sync --listen :8080 \
    --https-listen "" --access-token "$TOKEN" --state-dir /data/enginex/state --downloads /data/enginex/Stream \
    --deemixd "" --disable-guard &
ready=0
for _ in $(seq 300); do
    python3 -I -c 'import socket; socket.create_connection(("127.0.0.1", 8080), 1)' 2>/dev/null && { ready=1; break; }
    sleep 0.2
done
[ "$ready" = 1 ] || { echo "LOGCOPY FAIL|$board|boot $boot: stream-sync is not listening|"; exit 1; }
event "stream-sync listening"

if [ "$boot" = 1 ]; then
    preload=/tmp/enginex/libengine-ui-hook.so
    [ "$kind" = gen2 ] && preload="/tmp/enginex/identity.so /tmp/enginex/libengine-ui-hook.so"
    in_unit engine.service "${env_base[@]}" LD_LIBRARY_PATH=/usr/qt/lib QT_QPA_PLATFORM=offscreen QML_DISABLE_DISK_CACHE=1 \
        MALLOC_ARENA_MAX=1 ENGINEX_UI_HOOK="$preload" systemd-cat -t Engine sh -c 'ulimit -c 0; exec /tmp/enginex/engine-ui-guard launch /usr/Engine/Engine -d0' &
    sleep 3
    # A long session, replayed: the boot's first event, then about 110 s of a busy deck's lines.
    in_unit engine.service "${env_base[@]}" systemd-cat -t Engine sh -c 'sleep 0.5; echo "[C] sandbox 451: the first event of this boot"; sleep 0.5'
    lines=${LOGCOPY_LINES:-30000}
    python3 -I "$REPO/tools/az01-packer/log-copy-replay.py" --unit engine.service --lines "$lines" --seconds 105 "$W"/sources/* \
        | in_unit engine.service "${env_base[@]}" systemd-cat -t Engine &
    r1=$!
    python3 -I "$REPO/tools/az01-packer/log-copy-replay.py" --unit edisksd.service --lines $((lines / 15)) --seconds 105 "$W"/sources/* \
        | in_unit edisksd.service "${env_base[@]}" systemd-cat -t edisksd &
    r2=$!
    python3 -I "$REPO/tools/az01-packer/log-copy-replay.py" --unit enginex-stream-sync.service --lines $((lines / 60)) --seconds 105 "$W"/sources/* \
        | in_unit "$unit" "${env_base[@]}" systemd-cat -t stream-sync &
    r3=$!
    wait "$r1" "$r2" "$r3" || :
    event "replay done"
    # The copy at 2 minutes (stream-sync's start + 120 s), then the count of what the journal holds.
    for _ in $(seq 600); do grep -q ' file log-snapshot.txt.gz ' "$T" && break; sleep 0.5; done
    chroot "$R" journalctl --no-pager -q -b -o cat -u engine.service | wc -l > "$B/journal-engine-lines.txt" || :
    chroot "$R" journalctl --no-pager -q --disk-usage > "$B/journal-disk-usage.txt" 2>&1 || :
    # Three minutes after the start: the boot's last line, then a clean stop in systemctl's order.
    start=$(awk '$2 == "boot" {print $1; exit}' "$T")
    while [ "$(python3 -I -c "import time; print(int(time.time() - $start))")" -lt "${LOGCOPY_STOP_AFTER:-180}" ]; do sleep 1; done
    in_unit engine.service "${env_base[@]}" systemd-cat -t Engine sh -c 'sleep 0.5; echo "[W] sandbox 451: the last line before the stop"; sleep 0.5'
    sleep 0.5
    chroot "$R" journalctl --no-pager -o short-iso -u engine.service -n 5 > "$B/boot1-engine.txt" 2>&1 || :
    stop_unit engine.service
    stop_unit "$unit"
    chroot "$R" journalctl --no-pager -o short-iso -u "$unit" -n 20 > "$B/boot1-stream-sync.txt" 2>&1 || :
    # What the copy's read gets from journalctl, and what journalctl alone costs (uncapped): kept for profiling.
    python3 -I - "$R" "$B" <<'PY'
import resource, subprocess, sys, time
root, b = sys.argv[1:3]
units = ["engine.service", "stream-sync.service", "enginex-stream-sync.service", "engine-guardian.service",
         "enginex-deemixd.service", "enginex-power-profile.service", "enginex-perf-tune.service", "enginex-debloat.service",
         "enginex-data-grow.service", "enginex-sd-highspeed.service", "enginex-rkb.service", "enginex-sc6000-touch.service",
         "enginex-start-film.service"]
args = ["chroot", root, "journalctl", "--no-pager", "--quiet", "--all", "--reverse", "--boot", "--output=json",
        "--output-fields=MESSAGE,_SYSTEMD_UNIT,UNIT,_PID,_TRANSPORT,PRIORITY,SYSLOG_IDENTIFIER", "--lines=30000"] + ["--unit=" + u for u in units]
t0, r0 = time.time(), resource.getrusage(resource.RUSAGE_CHILDREN)
with open(b + "/units-read.json", "wb") as f:
    subprocess.run(args, stdout=f, check=False)
r1 = resource.getrusage(resource.RUSAGE_CHILDREN)
n = sum(1 for _ in open(b + "/units-read.json", "rb"))
print("LOGCOPY INFO|journalctl alone (uncapped): %d entries in %.2f s wall, %.2f s CPU|" % (
    n, time.time() - t0, r1.ru_utime + r1.ru_stime - r0.ru_utime - r0.ru_stime))
PY
    sleep 0.5
    event "shutdown"
    exit 0
fi

# boot 2: stream-sync has rotated boot 1's copy; download the log.
sleep 3
python3 -I - "$TOKEN" "$B/export.txt" <<'PY'
import sys, urllib.request
req = urllib.request.Request("http://127.0.0.1:8080/api/logs", headers={"Authorization": "Bearer " + sys.argv[1]})
data = urllib.request.urlopen(req, timeout=120).read()
open(sys.argv[2], "wb").write(data)
PY
ls -l "$state" > "$B/boot2-state.txt" 2>&1 || :
stop_unit "$unit"
exit 0
