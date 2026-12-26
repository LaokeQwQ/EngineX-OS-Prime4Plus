#!/usr/bin/env bash
# #451 review: what the deck's own systemd (PID 1) logs and does when engine.service is stopped, restarted
# and crashes, and the order in which it starts stream-sync and Engine. JP07 5.4.0.4 (EngineX image; the
# EngineX drop-ins are in its rootfs).
#
# The deck's systemd 255 runs as PID 1 of a private PID, mount, network and cgroup namespace, chrooted into
# the image's rootfs under a tmpfs overlay (the image is not written). It runs the stock engine.service
# (Type=forking, the stock engine script's loop as main PID) with the EngineX drop-ins, the real guard, the
# image's journald and this checkout's stream-sync. Engine is a stand-in at /usr/Engine/Engine (a real
# Engine needs a deck's display and identity; how PID 1 ends the unit does not depend on it). The stock
# scripts that touch hardware or /data's encryption are replaced by no-ops; the test's drop-ins add
# DefaultDependencies=no (no deck sysinit units), a deck core's quota (CPUQuota=18%) and stream-sync's
# sandbox flags, and mask the EngineX units engine.service wants. Nothing else of the units changes.
#
# Usage (on the ARM build host, as root, under `enginex-run sandbox`):
#   pid1-stop-sandbox.sh <new dir> <rootfs.ext2 of JP07> <armhf enginex-suite>
# Prints PID1 lines; the journal export and timelines stay in <dir>.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private directory required}")

if [ "${2:-}" != --inner ]; then
    EXT2=$(realpath "${2:?rootfs.ext2 required}") SUITE=$(realpath "${3:?armhf enginex-suite required}")
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing directory $W" >&2; exit 1; }
    mkdir -p "$W/data"
    cp "$EXT2" "$W/rootfs.ext2"
    cp "$SUITE" "$W/enginex-suite"
    cat > "$W/standin.c" <<'C'
/* Engine stand-in: runs until a signal ends it; renames its main thread as Engine does. */
#include <sys/prctl.h>
#include <unistd.h>
int main(void) { prctl(PR_SET_NAME, "SceneGraph"); for (;;) pause(); }
C
    arm-linux-gnueabihf-gcc -O2 -static -o "$W/Engine" "$W/standin.c"
    # The same, hung at a stop: it ignores SIGTERM, so PID 1 kills it after TimeoutStopSec.
    sed 's/prctl(PR_SET_NAME, "SceneGraph");/prctl(PR_SET_NAME, "SceneGraph"); signal(SIGTERM, SIG_IGN);/; s/#include <unistd.h>/#include <unistd.h>\n#include <signal.h>/' "$W/standin.c" > "$W/standin-hang.c"
    arm-linux-gnueabihf-gcc -O2 -static -o "$W/Engine-hang" "$W/standin-hang.c"
    # The boot's cgroup, removed however the run ends (EXIT trap; INT and TERM exit through it).
    CG=/sys/fs/cgroup/enginex-pid1-$$.slice
    child=
    drop() {
        [ -z "$child" ] || kill -TERM "$child" 2>/dev/null || :
        [ -d "$CG" ] || return 0
        if ! grep -q '^populated 0' "$CG/cgroup.events" 2>/dev/null; then
            echo 1 > "$CG/cgroup.kill" 2>/dev/null || :
            for _ in $(seq 100); do grep -q '^populated 0' "$CG/cgroup.events" 2>/dev/null && break; sleep 0.1; done
        fi
        local d
        for d in $(find "$CG" -mindepth 1 -type d | sort -r) "$CG"; do rmdir "$d" 2>/dev/null || echo "PID1 WARN|cgroup $d not removed|"; done
        [ ! -e "$CG" ] || echo "PID1 FAIL|cgroup $CG left on the host|"
    }
    trap drop EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    mkdir "$CG"
    ( echo "$BASHPID" > "$CG/cgroup.procs"; exec unshare -m -n -p -f -C --kill-child bash "$0" "$W" --inner ) &
    child=$!
    rc=0; wait "$child" || rc=$?
    child=
    python3 -I - "$W" <<'PY'
import json, sys
from pathlib import Path
w = Path(sys.argv[1])
checks = []
for name in ("boot-timeline.txt", "steps.txt"):
    p = w / name
    if p.exists():
        for line in p.read_text().splitlines():
            if line.startswith("CHECK "):
                checks.append(line)
                print("PID1 " + line[6:] + "|")
            else:
                print("PID1 INFO|" + line + "|")
ok = len(checks) == 5 and all(c.startswith("CHECK PASS") for c in checks)
print("PID1 RESULT|%s|%d checks|" % ("PASS" if ok else "FAIL", len(checks)))
sys.exit(0 if ok else 1)
PY
    exit $?
fi

# --- inside the namespaces: prepare the root, then become the deck's systemd (PID 1 of this namespace) ---
mount --make-rprivate /
ip link set lo up
L=$W/lower R=$W/root U=$W/upper
mkdir -p "$L" "$R" "$U"
mount -o loop,ro "$W/rootfs.ext2" "$L"
mount -t tmpfs tmpfs "$U"
mkdir -p "$U/up" "$U/work"
mount -t overlay overlay -o "lowerdir=$L,upperdir=$U/up,workdir=$U/work" "$R"
mount -t proc proc "$R/proc"
mount -t tmpfs tmpfs "$R/sys"
mkdir -p "$R/sys/fs/cgroup" "$R/sys/firmware/devicetree/base"
mount -t cgroup2 none "$R/sys/fs/cgroup"
printf 'JP07\0' > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,jp07\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
mount -t tmpfs tmpfs "$R/dev"
for n in null zero full random urandom tty; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
mkdir -p "$R/dev/shm" "$R/dev/pts"
mount --bind "$W/data" "$R/data"
# A boot of its own.
python3 -I -c 'import uuid; print(uuid.uuid4())' > "$W/boot-id"
mount --bind "$W/boot-id" "$R/proc/sys/kernel/random/boot_id"
printf '5404c0ffee451c0ffee451c0ffee4510\n' > "$R/etc/machine-id"
# The stand-in Engine, this checkout's stream-sync, no-ops for the stock scripts that touch hardware.
install -m 0755 "$W/Engine" "$R/usr/Engine/Engine"
mkdir -p "$R/usr/local/lib/enginex-test"
install -m 0755 "$W/enginex-suite" "$R/usr/local/lib/enginex-test/enginex-suite"
for f in /usr/Engine/Scripts/setup-prerequisites.sh /usr/Engine/Scripts/encrypt-fs.sh /usr/Engine/Scripts/cleanup \
         /usr/Engine/Scripts/cleanup-JP07.sh /usr/bin/az01-ethernet-speed /usr/sbin/az01-update /usr/bin/planck-remote-screen; do
    [ -e "$R$f" ] || [ -L "$R$f" ] || continue
    rm -f "$R$f"; printf '#!/bin/sh\nexit 0\n' > "$R$f"; chmod 0755 "$R$f"
done
E=$R/etc/systemd/system
for u in enginex-prepare.service enginex-sd-highspeed.service engine-guardian.service enginex-sc6000-touch.service \
         emergency.target rescue.target; do ln -sf /dev/null "$E/$u"; done
mkdir -p "$E/engine.service.d" "$E/stream-sync.service.d"
cat > "$E/engine.service.d/zz-pid1-sandbox.conf" <<'EOF'
[Unit]
DefaultDependencies=no
[Service]
# The deck's ExecStartPre runs enginex-debloat on the real rootfs; here only the guard's own step.
ExecStartPre=
ExecStartPre=/bin/mkdir -p -m 0700 /tmp/enginex-engine-home
ExecStartPre=-/etc/enginex/engine-ui-guard pre
CPUQuota=18%
Environment=QT_QPA_PLATFORM=offscreen
EOF
cat > "$E/stream-sync.service.d/zz-pid1-sandbox.conf" <<'EOF'
[Unit]
DefaultDependencies=no
[Service]
ExecStart=
ExecStart=/usr/local/lib/enginex-test/enginex-suite stream-sync --listen :8080 --https-listen "" --access-token sandbox-pid1-451 --state-dir /data/enginex/state --downloads /data/enginex/Stream --deemixd "" --disable-guard
CPUQuota=18%
CPUAffinity=
EOF
cat > "$E/enginex-pid1.target" <<'EOF'
[Unit]
Description=#451 PID 1 sandbox
DefaultDependencies=no
Wants=systemd-journald.socket systemd-journald-dev-log.socket systemd-journald.service stream-sync.service engine.service
After=systemd-journald.socket systemd-journald-dev-log.socket
EOF
mkdir -p "$R/data/enginex/state" "$R/data/enginex/ui"
# The steps, from a process of this namespace (it outlives the exec below: PID 1 adopts it).
(
    exec > "$W/steps.txt" 2>&1
    set +e
    trap 'timeout 60 chroot "$R" systemctl poweroff || kill -KILL 1' EXIT
    sc() { timeout 60 chroot "$R" systemctl "$@"; }
    mono() { awk '{print $1}' /proc/uptime; }
    up() { local i; for i in $(seq 600); do sc is-active --quiet "$1" && return 0; sleep 0.1; done; return 1; }
    # Seen from here (outside the chroot) a program's path carries the root's.
    engine_pid() { local p e; for p in "$R"/proc/[0-9]*; do e=$(readlink "$p/exe" 2>/dev/null) || continue; [ "$e" = "$R/usr/Engine/Engine" ] && { echo "${p##*/}"; return 0; }; done; return 1; }
    check() { if [ "$1" = 0 ]; then echo "CHECK PASS|$2"; else echo "CHECK FAIL|$2"; fi; }
    crash_state() { ls -l --time-style=+%s.%N "$R/data/enginex/state/log-crash.txt.gz" 2>/dev/null | awk '{print $6}' || :; }
    # The boot's order, from before PID 1 starts a unit: stream-sync's exec, the moment its Engine watcher is up
    # (it opens its inotify descriptor first thing), Engine's exec and first sighting. CLOCK_BOOTTIME, as
    # /proc/<pid>/stat's start times.
    timeout 90 python3 -I - "$R" "$W/watch-timeline.txt" <<'PY' &
import os, sys, time
root, out = sys.argv[1], sys.argv[2]
tck = os.sysconf("SC_CLK_TCK")
def now(): return time.clock_gettime(time.CLOCK_BOOTTIME)
def start(pid):
    with open(f"/proc/{pid}/stat") as f: return int(f.read().rsplit(")", 1)[1].split()[19]) / tck
suite, engine = root + "/usr/local/lib/enginex-test/enginex-suite", root + "/usr/Engine/Engine"
ss = eng = watch = None; lines = []
t_end = now() + 80
while now() < t_end and not (watch and eng):
    for d in os.listdir("/proc"):
        if not d.isdigit(): continue
        try: exe = os.readlink(f"/proc/{d}/exe")
        except OSError: continue
        if exe == suite and ss is None:
            ss = d; lines.append(f"stream-sync exec {start(d):.3f} s (first seen {now():.3f})")
        if exe == engine and eng is None:
            eng = d; lines.append(f"Engine exec {start(d):.3f} s (first seen {now():.3f})")
    if ss and not watch:
        # Two inotify descriptors: the settings watch (internal/cli/filewatch_linux.go) opens one just before,
        # the Engine watcher (its crash-record watch) the second.
        try:
            n = sum(os.readlink(f"/proc/{ss}/fd/{fd}") == "anon_inode:inotify" for fd in os.listdir(f"/proc/{ss}/fd"))
            if n >= 2:
                watch = now(); lines.append(f"stream-sync's Engine watcher up by {watch:.3f} s (its second inotify descriptor)")
        except OSError: pass
    time.sleep(0.002)
open(out, "w").write("\n".join(lines) + "\n")
PY
    for _ in $(seq 300); do [ -S "$R/run/systemd/private" ] && break; sleep 0.1; done
    up engine.service || { echo "engine.service did not start"; sc status engine.service stream-sync.service --no-pager; exit 1; }
    for _ in $(seq 300); do grep -q ':1F90 00000000:0000 0A' "$R/proc/net/tcp" 2>/dev/null && break; sleep 0.05; done
    listen=$(mono)
    for _ in $(seq 100); do engine_pid >/dev/null && break; sleep 0.1; done
    # The boot's order: when PID 1 started each main process, stream-sync's listener (its watcher starts before
    # it), and the stand-in Engine's own start.
    {
        ticks=$(getconf CLK_TCK)
        ep=$(engine_pid); est=$(awk '{print $22}' "$R/proc/$ep/stat")
        for u in stream-sync.service engine.service; do
            printf '%s ExecMainStart %s s (monotonic)\n' "$u" "$(sc show -p ExecMainStartTimestampMonotonic --value "$u" | awk '{printf "%.3f", $1/1e6}')"
            printf '%s ActiveEnter %s s\n' "$u" "$(sc show -p ActiveEnterTimestampMonotonic --value "$u" | awk '{printf "%.3f", $1/1e6}')"
        done
        printf 'stream-sync listening by %s s (uptime; its Engine watcher starts before its listener)\n' "$listen"
        printf 'Engine (stand-in, PID %s) exec at %s s (uptime)\n' "$ep" "$(awk -v t="$est" -v h="$ticks" 'BEGIN{printf "%.3f", t/h}')"
        wait
        cat "$W/watch-timeline.txt" 2>/dev/null
        # Which process PID 1 counts as engine.service's main process, and the unit's processes.
        mp=$(sc show -p MainPID --value engine.service)
        printf 'engine.service MainPID %s: %s\n' "$mp" "$(tr '\0' ' ' < "$R/proc/$mp/cmdline" 2>/dev/null)"
        for p in $(cat "$R/sys/fs/cgroup/system.slice/engine.service/cgroup.procs" 2>/dev/null); do
            printf 'engine.service process %s exe=%s cmd=%s\n' "$p" "$(readlink "$R/proc/$p/exe")" "$(tr '\0' ' ' < "$R/proc/$p/cmdline" | cut -c1-90)"
        done
        printf 'engine.service %s\n' "$(sc show -p Type -p SuccessExitStatus -p KillMode -p TimeoutStopUSec engine.service | tr '\n' ' ')"
    } > "$W/boot-timeline.txt"
    sleep 5
    echo "step restart: $(mono)"; c0=$(crash_state)
    sc restart engine.service; up engine.service; sleep 6
    echo "after restart: crash copy before='$c0' after='$(crash_state)'"
    [ "$c0" = "$(crash_state)" ]; check $? "systemctl restart engine.service wrote no crash copy"
    sleep 15
    echo "step stop: $(mono)"; c0=$(crash_state)
    sc stop engine.service; sleep 6
    echo "after stop: crash copy before='$c0' after='$(crash_state)'; engine.service $(sc is-active engine.service || :)"
    [ "$c0" = "$(crash_state)" ]; check $? "systemctl stop engine.service wrote no crash copy"
    # The same stop with PID 1 at debug level: what it says about the main process when it logs everything.
    sc start engine.service; up engine.service; sleep 15
    kill -s SIGRTMIN+22 1 # PID 1's log level: debug
    echo "step stop (PID 1 at debug level): $(mono)"; c0=$(crash_state)
    sc stop engine.service; sleep 6
    kill -s SIGRTMIN+23 1 # back to info
    echo "after debug stop: crash copy before='$c0' after='$(crash_state)'"
    [ "$c0" = "$(crash_state)" ]; check $? "systemctl stop with PID 1 at debug level wrote no crash copy"
    sc start engine.service; up engine.service; sleep 15
    ep=$(engine_pid)
    echo "step crash (SIGSEGV to Engine $ep): $(mono)"; t0=$(date +%s.%N)
    kill -SEGV "$ep"
    for _ in $(seq 100); do [ -n "$(crash_state)" ] && break; sleep 0.02; done
    ms=$(awk -v a="$(crash_state)" -v b="$t0" 'BEGIN{ if (a != "") printf "%.0f", (a-b)*1000; else print -1 }')
    echo "after crash: crash copy ${ms} ms after the signal (-1: none)"
    [ "$ms" -ge 0 ] && [ "$ms" -le 2000 ]; check $? "a crash under real PID 1: crash copy within 2 s (${ms} ms)"
    sleep 5
    # A stop that hangs: Engine ignores SIGTERM; PID 1 kills it when TimeoutStopSec=30 runs out. That is not
    # a clean stop: a crash copy names the kill (it may come when the pacer's gap after the crash copy above
    # ends, read up to the stop).
    install -m 0755 "$W/Engine-hang" "$R/usr/Engine/Engine.new" && mv -f "$R/usr/Engine/Engine.new" "$R/usr/Engine/Engine"
    sc restart engine.service; up engine.service; sleep 5
    echo "step hung stop: $(mono)"
    sc stop engine.service
    echo "after hung stop: engine.service $(sc is-active engine.service || :) at $(mono)"
    hung=
    for _ in $(seq 120); do
        hung=$(zcat "$R/data/enginex/state/log-crash.txt.gz" 2>/dev/null | grep -m1 '^-- Engine stop at' || :)
        case $hung in *SIGKILL*|*"timed out"*|*timeout*) break ;; esac
        sleep 1
    done
    echo "after hung stop: newest crash copy block: $hung"
    case $hung in *SIGKILL*|*"timed out"*|*timeout*) r=0 ;; *) r=1 ;; esac
    check $r "a stop that hung until PID 1's SIGKILL: crash copy naming the kill"
    timeout 60 chroot "$R" journalctl --no-pager -o short-precise -u engine.service -u stream-sync.service > "$W/journal-units.txt" 2>&1 || :
    timeout 60 chroot "$R" journalctl --no-pager -o short-precise > "$W/journal-all.txt" 2>&1 || :
    timeout 60 chroot "$R" journalctl --no-pager -o json -u engine.service > "$W/journal-engine.json" 2>&1 || :
    cp -a "$R/data/enginex/state" "$W/state" 2>/dev/null || :
    echo "step end: $(mono)"
) &
# Only PID 1 stays in the namespace's root cgroup (systemd moves itself to init.scope and enables controllers).
mkdir "$R/sys/fs/cgroup/pid1-steps.scope"
echo "$!" > "$R/sys/fs/cgroup/pid1-steps.scope/cgroup.procs"
exec chroot "$R" /usr/bin/env -i container=enginex-pid1 PATH=/usr/bin:/bin:/usr/sbin:/sbin /lib/systemd/systemd --unit=enginex-pid1.target --log-target=journal-or-kmsg
