#!/usr/bin/env bash
# #51 stop race (r2 RMZ2 gate, "Pro DJ Link loopback API syncs CDJ-3000 to Deck 3"): replay the gate's
# Pro DJ Link sequence against a real stream-sync on RMZ2's official rootfs, N rounds in a row:
#   share=1, wait until UDP 50000 and 50002 are open; share=0, wait until they are closed and
#   /tmp/enginex-prolink.json is gone; 23 ms later POST the gate's CDJ-3000.
# A round passes when the POST's answer and a read 1 s later (after any late stop or reconcile) both show
# "Prolink Gate" on Deck 3. The waits poll every 5 ms (the gate polls every 2 s), so the POST comes as
# early as the race allows.
#
# stream-sync runs in a private mount, PID and network namespace, chrooted into the lab's unpacked
# SYSTEM ONE rootfs (read-only, with tmpfs /data, /tmp, /run), with the deck's device-tree names. Nothing
# else of the deck runs: no Engine, no journald.
#
# REPLAY_HOGS=N: stream-sync shares one core (REPLAY_CORE, default 1) with N busy loops, as on a deck busy
# with Engine or a build host running gates; they are processes of the namespace and end with it.
#
# Usage (ARM build host, as root, under `enginex-run sandbox`):
#   [REPLAY_HOGS=N] prolink-stop-replay.sh <new dir> <arm64 enginex-suite> [rounds]
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private directory required}")
ROUNDS=${3:-20}

if [ "${4:-}" != --inner ]; then
    SUITE=$(realpath "${2:?arm64 enginex-suite required}")
    . "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
    LAB=${ENGINEX_LAB:-$legacy_lab}
    [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing directory $W" >&2; exit 1; }
    [ -x "$LAB/systemone-stock/rootfs/bin/sh" ] || [ -L "$LAB/systemone-stock/rootfs/bin/sh" ] || { echo "no unpacked SYSTEM ONE rootfs in $LAB" >&2; exit 1; }
    mkdir -p "$W"
    cp "$SUITE" "$W/enginex-suite"
    ln -s "$LAB/systemone-stock/rootfs" "$W/rootfs.dir"
    exec unshare -m -n -p -f --kill-child bash "$0" "$W" "$SUITE" "$ROUNDS" --inner
fi

mount --make-rprivate /
ip link set lo up
R=$W/root
mkdir -p "$R"
mount --bind "$(readlink -f "$W/rootfs.dir")" "$R"
mount -o remount,ro,bind "$R"
for d in tmp run dev data; do mount -t tmpfs tmpfs "$R/$d"; done
mount -t tmpfs tmpfs "$R/sys"
mkdir -p "$R/sys/firmware/devicetree/base" "$R/dev/shm" "$R/tmp/enginex" "$R/data/enginex/ui" "$R/data/enginex/state"
printf 'RMZ2\0' > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,rmz2\0rockchip,rk3588\0' > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc proc "$R/proc"
for n in null zero random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
cp "$W/enginex-suite" "$R/tmp/enginex/enginex-suite"
printf 'prolink_share=0\n' > "$R/data/enginex/ui/settings.conf"
pin=()
if [ "${REPLAY_HOGS:-0}" -gt 0 ]; then
    pin=(taskset -c "${REPLAY_CORE:-1}")
    for _ in $(seq "$REPLAY_HOGS"); do "${pin[@]}" sh -c 'while :; do :; done' & done
    echo "PROLINK INFO|stream-sync shares core ${REPLAY_CORE:-1} with $REPLAY_HOGS busy loops|"
fi
"${pin[@]}" chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp \
    /tmp/enginex/enginex-suite stream-sync --listen :8080 --https-listen "" --access-token sandbox-prolink-51 \
    --state-dir /data/enginex/state --downloads /data/enginex/Stream --deemixd "" --disable-guard > "$W/stream-sync.log" 2>&1 &
python3 -I - "$R" "$ROUNDS" "$W/rounds.txt" <<'PY'
import json, os, socket, sys, time, urllib.request
root, rounds, out = sys.argv[1], int(sys.argv[2]), sys.argv[3]
gate = b'{"number":1,"name":"CDJ-3000","track_id":77,"bpm":128.0,"playing":true,"title":"Prolink Gate"}'
def call(method, path, body=None):
    r = urllib.request.Request("http://127.0.0.1:8080" + path, data=body, method=method)
    return json.loads(urllib.request.urlopen(r, timeout=10).read() or b"{}")
def udp_ports():
    ports = set()
    for name in ("udp", "udp6"):
        try:
            for line in open(os.path.join(root, "proc/net", name)).read().splitlines()[1:]:
                local = line.split()[1]
                ports.add(int(local.rsplit(":", 1)[1], 16))
        except OSError:
            pass
    return ports & {50000, 50001, 50002}
def wait(cond, what, limit=15.0):
    end = time.monotonic() + limit
    while not cond():
        if time.monotonic() > end:
            raise SystemExit("PROLINK FAIL|" + what + "|")
        time.sleep(0.005)
def deck3(j):
    return (j.get("decks") or {}).get("3", {}).get("title")
for _ in range(300):
    try:
        socket.create_connection(("127.0.0.1", 8080), 1).close()
        break
    except OSError:
        time.sleep(0.1)
else:
    raise SystemExit("PROLINK FAIL|stream-sync is not listening|")
passed, lines = 0, []
for i in range(1, rounds + 1):
    call("POST", "/v1/enginex/prolink?share=1")
    wait(lambda: {50000, 50002} <= udp_ports(), "round %d: UDP 50000 and 50002 did not open" % i)
    call("POST", "/v1/enginex/prolink?share=0")
    t0 = time.monotonic()
    wait(lambda: not udp_ports() and not os.path.exists(os.path.join(root, "tmp/enginex-prolink.json")), "round %d: not closed and clean" % i)
    clean = time.monotonic() - t0
    time.sleep(0.023)
    answer = deck3(call("POST", "/v1/enginex/prolink", gate))
    time.sleep(1.0)
    later = deck3(call("GET", "/v1/enginex/prolink"))
    ok = answer == "Prolink Gate" and later == "Prolink Gate"
    passed += ok
    line = "PROLINK %s|round %d|closed and clean %.0f ms after share=0; answer Deck 3=%r; 1 s later Deck 3=%r|" % ("PASS" if ok else "FAIL", i, clean * 1000, answer, later)
    print(line, flush=True)
    lines.append(line)
open(out, "w").write("\n".join(lines) + "\n")
print("PROLINK RESULT|%s|%d of %d rounds|" % ("PASS" if passed == rounds else "FAIL", passed, rounds))
sys.exit(0 if passed == rounds else 1)
PY
