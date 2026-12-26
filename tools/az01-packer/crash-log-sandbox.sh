#!/bin/bash
# #451 crash-log capture, real Engine, sandbox only (native ARM build host; never a deck). For each board:
#   boot 1: the board's own systemd-journald (a RAM journal, as on the deck), this tree's stream-sync and the
#           real Engine through this tree's engine-ui-guard; after 30 s Engine gets SIGSEGV, 2 s later stream-sync
#           gets SIGKILL and the whole boot is killed: a hard reset (the RAM journal is gone with it);
#   boot 2: a new boot id, journald and stream-sync again on the same /data; the Web Console log download must
#           show the crash lines under "Last crash" or "Previous boot".
# Engine and stream-sync run in a private cgroup namespace under system.slice/<unit>, so journald gives their
# lines the deck's _SYSTEMD_UNIT and the export's --unit reads find them. Nothing touches the host's journal,
# services or cgroups outside the namespace (the namespace's cgroups are removed with it).
#   bash tools/az01-packer/crash-log-sandbox.sh <new-private-dir> [BOARD ...]     (default: JP07 JP21)
#   JP07: first generation, the EngineX 5.4.0.4 JP07 image's rootfs (CRASHLOG_JP07_IMG, else <lab>/release-5.4.0.4/).
#   JP21: second-generation armhf (SC LIVE 4), the official 5.4.0 rootfs from the lab, with the identity fixture.
#   RMZ2: AZ04 (SYSTEM ONE, 64-bit), the lab's unpacked official 5.4.0 rootfs (<lab>/systemone-stock/rootfs); needs
#         CRASHLOG_AZ04_IDENTITY_C=<the identity fixture source that knows the AZ04 Engine> (64-bit lane A's).
#         The UI hook is not loaded there (the watcher and the copy do not depend on it).
#   CRASHLOG_SUITE=<armhf enginex-suite> reuses a build; CRASHLOG_ENGINE_SECONDS (30) and CRASHLOG_RESET_AFTER (2).
#   CRASHLOG_STOP=term: instead of the crash, stop Engine as systemd does (SIGTERM to the guard and Engine, a service
#   restart or shutdown): no crash copy may be written and the next download has no "Last crash".
# Run it under the build host's `enginex-run sandbox` slot; it takes no lock itself.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
LAB=$ENGINEX_LAB
W=$(realpath -m "${1:?new private sandbox directory required}")
TOKEN=sandbox-crashlog-451

kind_of() {
    case "$1" in
        JP07) echo gen1 stream-sync.service ;;
        JP21) echo gen2 enginex-stream-sync.service ;;
        RMZ2) echo az04 enginex-stream-sync.service ;;
        *) echo "unsupported board $1" >&2; return 1 ;;
    esac
}

if [ "${2:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    shift
    boards=("$@")
    [ "${#boards[@]}" -gt 0 ] || boards=(JP07 JP21)
    mkdir -p "$W"
    if [ -n "${CRASHLOG_SUITE:-}" ]; then
        cp "$CRASHLOG_SUITE" "$W/enginex-suite"
    else
        (cd "$REPO" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -o "$W/enginex-suite" ./cmd/enginex-suite)
    fi
    chmod 0755 "$W/enginex-suite"
    arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    case " ${boards[*]} " in *" RMZ2 "*)
        (cd "$REPO" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o "$W/enginex-suite-arm64" ./cmd/enginex-suite)
        gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/identity-arm64.so" "${CRASHLOG_AZ04_IDENTITY_C:?RMZ2 needs CRASHLOG_AZ04_IDENTITY_C}"
        ;;
    esac
    fail=0
    for board in "${boards[@]}"; do
        read -r kind unit < <(kind_of "$board")
        B=$W/$board
        mkdir -p "$B/data"
        case "$board" in
            JP07)
                img=${CRASHLOG_JP07_IMG:-$LAB/release-5.4.0.4/SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img}
                python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$img" --output "$B/image" > "$B/unpack.json"
                grep -q '"verified": true' "$B/unpack.json" || { echo "CRASHLOG FAIL|$board|image not verified|"; exit 1; }
                mv "$B/image/rootfs.ext2" "$B/rootfs.ext2"
                # Scratch is deleted only when nothing is mounted under it, and never across a file system boundary.
                if findmnt -rn -o TARGET | awk -v d="$B/image" 'index($0, d) == 1 && (length($0) == length(d) || substr($0, length(d) + 1, 1) == "/") { f = 1 } END { exit !f }'; then
                    echo "CRASHLOG FAIL|$board|something is still mounted under $B/image; not deleted|"; exit 1
                fi
                rm -rf --one-file-system -- "$B/image"
                echo "CRASHLOG INFO|$board|rootfs of $(basename "$img") sha256 $(sha256sum "$img" | cut -c1-16)|"
                ;;
            JP21)
                img=$LAB/fw-5.4.0/SCLIVE4-5.4.0-Update.img
                python3 - "$REPO" "$img" "$B/rootfs.ext2" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
payload = b[r['offset']:r['offset']+r['size']]
out.write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
                echo "CRASHLOG INFO|$board|official rootfs of $(basename "$img") sha256 $(sha256sum "$img" | cut -c1-16)|"
                ;;
            RMZ2)
                ln -s "$LAB/systemone-stock/rootfs" "$B/rootfs.dir"
                echo "CRASHLOG INFO|$board|official AZ04 rootfs $LAB/systemone-stock/rootfs (Engine sha256 $(sha256sum "$LAB/systemone-stock/rootfs/usr/Engine/Engine" | cut -c1-16))|"
                ;;
        esac
        ok=1
        for boot in 1 2; do
            unshare -m -n -p -f -C --kill-child bash "$0" "$W" --inner "$board" "$boot" || { ok=0; break; }
        done
        if [ "$ok" = 1 ]; then
            python3 -I "$REPO/tools/az01-packer/crash-log-sandbox-check.py" "$B" "$unit" "${CRASHLOG_STOP:-crash}" || ok=0
        fi
        [ "$ok" = 1 ] || fail=1
    done
    [ "$fail" = 0 ] && echo "CRASHLOG RESULT|PASS|${boards[*]}|" || echo "CRASHLOG RESULT|FAIL|${boards[*]}|"
    exit "$fail"
fi

# --- one boot, inside unshare -m -n -p -f -C (this shell is PID 1 of the boot) ---
board=${3:?board} boot=${4:?boot}
read -r kind unit < <(kind_of "$board")
B=$W/$board
R=$B/root$boot
CG=$R/sys/fs/cgroup
mkdir -p "$R"
mount --make-rprivate /
ip link set lo up
if [ "$kind" = az04 ]; then
    mount --bind "$(readlink -f "$B/rootfs.dir")" "$R"
    mount -o remount,ro,bind "$R"
else
    mount -o loop,ro "$B/rootfs.ext2" "$R"
fi
for d in tmp run dev sys; do mount -t tmpfs tmpfs "$R/$d"; done
if [ -d "$R/var/volatile" ]; then
    mount -t tmpfs tmpfs "$R/var/volatile"
    mkdir -p "$R/var/volatile/log" "$R/var/volatile/tmp" "$R/var/volatile/cache"
fi
mount --bind "$B/data" "$R/data"
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" \
    "$R/run/systemd/journal" "$R/tmp/home" "$R/tmp/enginex" "$CG"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=$(echo "$board" | tr A-Z a-z)
printf '%s\0' "$board" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
case $kind in
    gen1) printf "inmusic,%s\0rockchip,rk3288\0" "$lower" > "$R/sys/firmware/devicetree/base/compatible" ;;
    gen2) printf "inmusic,%s\0inmusic,az05\0rockchip,rk3288\0" "$lower" > "$R/sys/firmware/devicetree/base/compatible" ;;
    az04) printf "inmusic,%s\0rockchip,rk3588\0" "$lower" > "$R/sys/firmware/devicetree/base/compatible" ;;
esac
mount -t proc proc "$R/proc"
# A boot that fails keeps its RAM journal's files (the journal goes with the boot otherwise; read them with
# journalctl --directory on the host).
trap 'rc=$?; if [ "$rc" != 0 ]; then mkdir -p "$B/journal-boot$boot" && cp -a "$R/run/log/journal/." "$B/journal-boot$boot/" 2>/dev/null; fi; exit "$rc"' EXIT
# A boot of its own: journald, journalctl --boot and stream-sync all read this boot id.
python3 -I -c 'import uuid; print(uuid.uuid4())' > "$B/boot-id-$boot"
mount --bind "$B/boot-id-$boot" "$R/proc/sys/kernel/random/boot_id"
if [ -e "$R/etc/machine-id" ]; then
    printf '5404c0ffee451c0ffee451c0ffee4510\n' > "$B/machine-id"
    mount --bind "$B/machine-id" "$R/etc/machine-id"
fi
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$B/interrupts"
irqs=41
if [ "$kind" = az04 ]; then
    printf ' 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' >> "$B/interrupts"
    irqs="41 42 43"
fi
mount --bind "$B/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
for n in $irqs; do mkdir -p "$R/proc/irq/$n"; printf 'f\n' > "$R/proc/irq/$n/smp_affinity"; printf '0-3\n' > "$R/proc/irq/$n/smp_affinity_list"; done
mount -t cgroup2 none "$CG"
for u in systemd-journald.service "$unit" engine.service; do mkdir -p "$CG/system.slice/$u"; done
cp "$REPO/rootfs-overlay/etc/enginex/engine-ui-guard" "$REPO/rootfs-overlay/usr/libexec/enginex-migration" "$R/tmp/enginex/"
if [ "$kind" = az04 ]; then
    cp "$W/enginex-suite-arm64" "$R/tmp/enginex/enginex-suite"
    cp "$W/identity-arm64.so" "$R/tmp/enginex/identity.so"
else
    cp "$W/enginex-suite" "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$W/identity.so" "$R/tmp/enginex/"
fi
for tool in /lib/systemd/systemd-journald /usr/bin/systemd-cat /usr/bin/journalctl; do
    [ -x "$R$tool" ] || [ -x "$R/usr$tool" ] || { echo "CRASHLOG FAIL|$board|rootfs has no $tool|"; exit 1; }
done
journald=/lib/systemd/systemd-journald; [ -x "$R$journald" ] || journald=/usr/lib/systemd/systemd-journald
env_base=(/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home)
# Each daemon joins its unit's cgroup before it starts, so journald names its lines after the unit.
in_unit() { local u=$1; shift; ( echo "$BASHPID" > "$CG/system.slice/$u/cgroup.procs"; exec chroot "$R" "$@" ); }
# The same, with stdout and stderr on a journal stream whose header names the unit (journald's stdout protocol:
# identifier, unit, priority, level prefix, forward to syslog, kmsg, console), then the command in the chroot.
in_unit_stream() {
    local u=$1 id=$2; shift 2
    ( echo "$BASHPID" > "$CG/system.slice/$u/cgroup.procs"
      exec python3 -I -c '
import os, socket, sys
path, unit, ident = sys.argv[1:4]
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.connect(path)
s.shutdown(socket.SHUT_RD)
s.sendall(("%s\n%s\n6\n1\n0\n0\n0\n" % (ident, unit)).encode())
fd = s.detach()
os.dup2(fd, 1); os.dup2(fd, 2); os.close(fd)
os.execvp(sys.argv[4], sys.argv[4:])' "$R/run/systemd/journal/stdout" "$u" "$id" chroot "$R" "$@" )
}
in_unit systemd-journald.service "$journald" > "$B/journald-$boot.log" 2>&1 &
for _ in $(seq 100); do [ -S "$R/run/systemd/journal/stdout" ] && break; sleep 0.1; done
[ -S "$R/run/systemd/journal/stdout" ] || { echo "CRASHLOG FAIL|$board|boot $boot: journald did not start|"; cat "$B/journald-$boot.log"; exit 1; }
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$B/dbus-$boot.log" 2>&1 || :
in_unit "$unit" "${env_base[@]}" systemd-cat -t stream-sync /tmp/enginex/enginex-suite stream-sync --listen :8080 \
    --https-listen "" --access-token "$TOKEN" --state-dir /data/enginex/state --downloads /data/enginex/Stream \
    --deemixd "" --disable-guard &
ss=$!
ready=0
for _ in $(seq 150); do
    python3 -I -c 'import socket; socket.create_connection(("127.0.0.1", 8080), 1)' 2>/dev/null && { ready=1; break; }
    sleep 0.2
done
[ "$ready" = 1 ] || { echo "CRASHLOG FAIL|$board|boot $boot: stream-sync is not listening|"; chroot "$R" journalctl --no-pager -o short-iso -n 60 > "$B/boot$boot-journal.txt" 2>&1; exit 1; }
state=$B/data/enginex/state
# A process of this boot by its program (Engine renames its main thread, so not by its name).
ns_pid() { local p e; for p in "$R"/proc/[0-9]*; do e=$(readlink "$p/exe" 2>/dev/null) || continue; [ "${e##*/}" = "$1" ] && { echo "${p##*/}"; return 0; }; done; return 1; }
cputicks() { awk '{print $14+$15+$16+$17}' "$R/proc/$1/stat"; }

if [ "$boot" = 1 ]; then
    case $kind in
        gen1) preload=/tmp/enginex/libengine-ui-hook.so ;;
        gen2) preload="/tmp/enginex/identity.so /tmp/enginex/libengine-ui-hook.so" ;;
        az04) preload=/tmp/enginex/identity.so ;;
    esac
    # Engine's output goes to a journal stream that names its unit, as the stream PID 1 opens for engine.service
    # does (CRASHLOG_UNIT_STREAM=0: systemd-cat's, which names none). journald falls back to that name when it cannot
    # read a line's cgroup: with systemd-cat the guard's last line at a stop sometimes had no unit (2 of 6 runs).
    if [ "${CRASHLOG_UNIT_STREAM:-1}" = 0 ]; then
        in_unit engine.service "${env_base[@]}" LD_LIBRARY_PATH=/usr/qt/lib QT_QPA_PLATFORM=offscreen QML_DISABLE_DISK_CACHE=1 \
            MALLOC_ARENA_MAX=1 ENGINEX_UI_HOOK="$preload" systemd-cat -t Engine sh -c 'ulimit -c 0; exec /tmp/enginex/engine-ui-guard launch /usr/Engine/Engine -d0' &
    else
        in_unit_stream engine.service Engine "${env_base[@]}" LD_LIBRARY_PATH=/usr/qt/lib QT_QPA_PLATFORM=offscreen QML_DISABLE_DISK_CACHE=1 \
            MALLOC_ARENA_MAX=1 ENGINEX_UI_HOOK="$preload" sh -c 'ulimit -c 0; exec /tmp/enginex/engine-ui-guard launch /usr/Engine/Engine -d0' &
    fi
    sleep "${CRASHLOG_ENGINE_SECONDS:-30}"
    for p in "$R"/proc/[0-9]*; do
        printf '%s comm=%s exe=%s cmd=%s\n' "${p##*/}" "$(cat "$p/comm" 2>/dev/null)" "$(readlink "$p/exe" 2>/dev/null)" "$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null | cut -c1-80)"
    done > "$B/boot1-processes.txt"
    engine=$(ns_pid Engine) || { echo "CRASHLOG FAIL|$board|Engine is not running after ${CRASHLOG_ENGINE_SECONDS:-30} s|"; chroot "$R" journalctl --no-pager -n 40 > "$B/boot1-journal.txt"; exit 1; }
    if ! sspid=$(ns_pid enginex-suite); then
        st=0; wait "$ss" || st=$?
        echo "CRASHLOG FAIL|$board|stream-sync is not running after ${CRASHLOG_ENGINE_SECONDS:-30} s; it ended with status $st|"
        timeout 20 chroot "$R" journalctl --no-pager -o short-iso -u "$unit" -n 200 > "$B/boot1-stream-sync.txt" 2>&1 || :
        exit 1
    fi
    ls "$state" > "$B/boot1-state-before.txt" 2>&1 || :
    # A line Engine's unit logs just before the crash: the copy must hold the moments before the stop.
    # The writer stays a moment, so journald still finds its cgroup (its unit) when it takes the stream.
    in_unit engine.service "${env_base[@]}" systemd-cat -t Engine sh -c 'sleep 0.5; echo "[W] sandbox 451: the last line before the crash"; sleep 0.5'
    sleep 0.2
    before=$(cputicks "$sspid")
    t0=$(date +%s%N)
    if [ "${CRASHLOG_STOP:-crash}" = term ]; then
        # systemd's stop: SIGTERM to every process of the unit (the guard traps it and waits for Engine).
        guard=$(awk '{print $4}' "$R/proc/$engine/stat")
        kill -TERM "$guard" "$engine"
    else
        kill -SEGV "$engine"
    fi
    saved_ms=-1
    while [ $(( ($(date +%s%N) - t0) / 1000000 )) -lt "$(( ${CRASHLOG_RESET_AFTER:-2} * 1000 ))" ]; do
        if [ "$saved_ms" = -1 ] && [ -s "$state/log-crash.txt.gz" ]; then saved_ms=$(( ($(date +%s%N) - t0) / 1000000 )); fi
        sleep 0.02
    done
    after=$(cputicks "$sspid")
    echo "CRASHLOG INFO|$board|Engine PID $engine got SIG$([ "${CRASHLOG_STOP:-crash}" = term ] && echo TERM || echo SEGV) after ${CRASHLOG_ENGINE_SECONDS:-30} s; crash copy on /data after ${saved_ms} ms (-1: none); stream-sync CPU meanwhile $(( (after - before) * 10 )) ms (children included)|"
    ls -l "$state" > "$B/boot1-state-at-reset.txt" 2>&1 || :
    # Evidence only (read-only): what this boot's journal said, before the reset loses it.
    chroot "$R" journalctl --no-pager -o short-iso -u "$unit" -n 15 > "$B/boot1-stream-sync.txt" 2>&1 || :
    chroot "$R" journalctl --no-pager -o short-iso -u engine.service -n 15 > "$B/boot1-engine.txt" 2>&1 || :
    # The guard's stream, whatever unit its lines got (evidence for the stream's attribution).
    chroot "$R" journalctl --no-pager -o json --output-fields=MESSAGE,_SYSTEMD_UNIT,_PID -t Engine -n 6 > "$B/boot1-guard-stream.json" 2>&1 || :
    # The hard reset: stream-sync gets SIGKILL, then everything else in this boot (unshare --kill-child).
    kill -KILL "$sspid"
    echo "CRASHLOG INFO|$board|boot 1 reset hard $(( ($(date +%s%N) - t0) / 1000000 )) ms after Engine's stop|"
    exit 0
fi

# boot 2: stream-sync starts (rotating the earlier boot's copies), then the log download.
sleep 2
python3 -I - "$TOKEN" "$B/export.txt" <<'PY'
import sys, urllib.request
req = urllib.request.Request("http://127.0.0.1:8080/api/logs", headers={"Authorization": "Bearer " + sys.argv[1]})
open(sys.argv[2], "wb").write(urllib.request.urlopen(req, timeout=60).read())
PY
ls -l "$state" > "$B/boot2-state.txt" 2>&1 || :
cp "$state/log-crash.txt.gz" "$B/log-crash.txt.gz" 2>/dev/null || :
kill -TERM "$ss" 2>/dev/null || :
sleep 1
exit 0
