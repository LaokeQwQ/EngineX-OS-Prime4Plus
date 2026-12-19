#!/bin/sh
# Official Mods on the real deck rootfs, without Python (#208).
#
# Run as root on an arm64 build host (32-bit EL0 for the armhf case), never on a deck:
#   sh tools/mods/test_mods_chroot.sh <rootfs-dir> <armv7|arm64> [packages-dir]
# <rootfs-dir> is an unpacked Engine OS rootfs (gen-1 5.3.0 rootfs.ext2 mounted
# read-only, gen-2 SC LIVE 4 or AZ04 rootfs directory). For each official Mod the
# package is copied to a tmpfs /data/mods/<id>, then `start.sh start` -> health (GET
# /status from inside the chroot) -> `start.sh stop` run in `unshare -m -n -p` + chroot,
# so nothing touches the host. armv7 runs under `setarch linux32` (uname -m: armv8l).
set -eu
ROOTFS=$(cd "$1" && pwd)
ARCH=$2
REPO=$(cd "$(dirname "$0")/../.." && pwd)
PKGS=$(cd "${3:-$REPO/docs/mods/packages}" && pwd)
case "$ARCH" in armv7) personality="setarch linux32" ;; arm64) personality= ;; *) echo "arch must be armv7 or arm64" >&2; exit 2 ;; esac
[ "$(id -u)" = 0 ] || { echo "needs root (unshare/chroot)" >&2; exit 2; }
WORK=$(mktemp -d /var/tmp/mods-chroot.XXXXXX)
trap 'rm -rf "$WORK"' EXIT
fail=0
for pkg in "$PKGS"/*.tar.gz; do
    id=$(basename "$pkg" | sed 's/-[0-9][0-9.]*\.tar\.gz$//')
    [ "$id" = tailscale-remote ] && continue
    tar -xzOf "$pkg" mod.json | grep -q '"script"' || continue # declarative QML Mod (community): no start.sh to run
    mkdir -p "$WORK/$id"
    tar -xzf "$pkg" -C "$WORK/$id"
    out=$WORK/$id.log
    if unshare -m -n -p -f --kill-child sh -s "$ROOTFS" "$WORK/$id" "$id" "$personality" >"$out" 2>&1 <<'EOS'
set -eu
ROOTFS=$1 PKG=$2 ID=$3 PERS=$4
R=$PKG.root && mkdir "$R" # inside the caller's work dir, removed with it
mount --make-rprivate /
mount --bind "$ROOTFS" "$R"
mount -o remount,bind,ro "$R"
for d in tmp run data var/volatile; do [ -d "$R/$d" ] && mount -t tmpfs tmpfs "$R/$d"; done
mount -t proc proc "$R/proc"
mount -t tmpfs tmpfs "$R/dev" && for n in null zero urandom random; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
ip link set lo up 2>/dev/null || ifconfig lo 127.0.0.1 up
mkdir -p "$R/data/mods/$ID" && cp -a "$PKG/." "$R/data/mods/$ID/"
run() { $PERS chroot "$R" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin ENGINEX_MOD_STATE=/data/enginex/mods-state "$@"; }
if run sh -c 'command -v python3 || command -v python'; then echo "FAIL python present in the rootfs PATH"; exit 1; fi
echo "uname -m: $(run uname -m)"
helper=$(run sh -c 'case $(uname -m) in aarch64|arm64) echo arm64;; *) echo armv7;; esac')
if [ "$ID" = splash-manager ]; then
    for lang in en zh-Hans zh-Hant es; do
        mkdir -p "$R/data/enginex/ui/packs/$lang/Skins/Embedded/img"
        printf 'STOCK-V1-%s\n' "$lang" >"$R/data/enginex/ui/packs/$lang/Skins/Embedded/img/SplashScreen.png"
    done
    run sh /data/mods/$ID/start.sh start
    read -r pid _ <"$R/data/enginex/mods-state/$ID/server.pid"
    grep -q "splash-server-$helper" "$R/proc/$pid/cmdline" 2>/dev/null || { tr '\0' ' ' <"$R/proc/$pid/cmdline"; exit 1; }
    run /data/mods/$ID/bin/splash-server-$helper health-once && echo "health OK ($helper, pid $pid)"
    printf '\211\120\116\107\015\012\032\012\000\000\000\015\111\110\104\122\000\000\000\001\000\000\000\001\010\002\000\000\000\220\167\123\336\000\000\000\014\111\104\101\124\170\234\143\370\317\300\000\000\003\001\001\000\311\376\222\357\000\000\000\000\111\105\116\104\256\102\140\202' >"$R/tmp/custom.png"
    run sh -c '(printf "POST /upload HTTP/1.1\r\nHost: 127.0.0.1:8081\r\nContent-Type: image/png\r\nContent-Length: 69\r\nConnection: close\r\n\r\n"; cat /tmp/custom.png) | nc 127.0.0.1 8081 | grep -q "200 OK"'
    for lang in en zh-Hans zh-Hant es; do
        for v in SplashScreen.png SplashScreen_16x9.png SplashScreen_portrait.png; do
            cmp -s "$R/tmp/custom.png" "$R/data/enginex/ui/packs/$lang/Skins/Embedded/img/$v" || { echo "FAIL upload missing $lang/$v"; exit 1; }
        done
    done
    kill -TERM "$pid"
    i=0; while [ -d "$R/proc/$pid" ] && ! grep -q '^State:.*Z' "$R/proc/$pid/status" && [ "$i" -lt 20 ]; do sleep 0.05; i=$((i+1)); done
    grep -q '^State:.*Z' "$R/proc/$pid/status" 2>/dev/null || [ ! -d "$R/proc/$pid" ] || { echo "FAIL splash-server did not exit on SIGTERM"; exit 1; }
    ! run /data/mods/$ID/bin/splash-server-$helper health-once >/dev/null 2>&1 || { echo "FAIL port 8081 still listening after SIGTERM"; exit 1; }
    cmp -s "$R/tmp/custom.png" "$R/data/enginex/ui/packs/en/Skins/Embedded/img/SplashScreen.png" || { echo "FAIL SIGTERM wiped custom splash"; exit 1; }
    printf 'STOCK-V2-en\n' >"$R/data/enginex/ui/packs/en/Skins/Embedded/img/SplashScreen.png"
    rm -f "$R/data/enginex/ui/packs/en/Skins/Embedded/img/SplashScreen_16x9.png"
    mkdir -p "$R/data/enginex/ui/packs/fr/Skins/Embedded/img"
    printf 'STOCK-V2-fr\n' >"$R/data/enginex/ui/packs/fr/Skins/Embedded/img/SplashScreen.png"
    run sh /data/mods/$ID/start.sh start
    read -r pid _ <"$R/data/enginex/mods-state/$ID/server.pid"
    for lang in en zh-Hans zh-Hant es fr; do
        for v in SplashScreen.png SplashScreen_16x9.png SplashScreen_portrait.png; do
            cmp -s "$R/tmp/custom.png" "$R/data/enginex/ui/packs/$lang/Skins/Embedded/img/$v" || { echo "FAIL reapply missing $lang/$v"; exit 1; }
        done
    done
    printf 'STOCK-V2-en\n' | cmp -s - "$R/data/enginex/mods-state/$ID/backup/en__SplashScreen.png" || { echo "FAIL firmware backup refresh"; exit 1; }
    run sh /data/mods/$ID/start.sh stop
    [ ! -e "$R/data/enginex/mods-state/$ID/server.pid" ] || { echo "FAIL pid file left"; exit 1; }
    grep -q '^State:.*Z' "$R/proc/$pid/status" 2>/dev/null || [ ! -d "$R/proc/$pid" ] || { echo "FAIL splash-server still running"; exit 1; }
    ! run /data/mods/$ID/bin/splash-server-$helper health-once >/dev/null 2>&1 || { echo "FAIL port 8081 still listening after stop"; exit 1; }
    printf 'STOCK-V2-en\n' | cmp -s - "$R/data/enginex/ui/packs/en/Skins/Embedded/img/SplashScreen.png" || { echo "FAIL en stock v2 not restored"; exit 1; }
    printf 'STOCK-V2-fr\n' | cmp -s - "$R/data/enginex/ui/packs/fr/Skins/Embedded/img/SplashScreen.png" || { echo "FAIL fr stock v2 not restored"; exit 1; }
    for lang in en zh-Hans zh-Hant es fr; do
        for v in SplashScreen_16x9.png SplashScreen_portrait.png; do
            [ ! -e "$R/data/enginex/ui/packs/$lang/Skins/Embedded/img/$v" ] || { echo "FAIL $lang/$v left behind after stop"; exit 1; }
        done
    done
    echo "stop OK"
elif [ "$ID" = dual-os-switch ]; then
    run sh /data/mods/$ID/start.sh start
    read -r pid _ <"$R/data/enginex/mods-state/$ID/helper.pid"
    grep -q "dual-os-helper-$helper" "$R/proc/$pid/cmdline" 2>/dev/null || { tr '\0' ' ' <"$R/proc/$pid/cmdline"; exit 1; }
    run /data/mods/$ID/bin/dual-os-helper-$helper health-once && echo "health OK ($helper, pid $pid)"
    run sh /data/mods/$ID/start.sh stop
    [ ! -e "$R/data/enginex/mods-state/$ID/helper.pid" ] || { echo "FAIL pid file left"; exit 1; }
    [ ! -d "$R/proc/$pid" ] || grep -q '^State:.*Z' "$R/proc/$pid/status" || { echo "FAIL dual-os-helper still running"; exit 1; }
    echo "stop OK"
else
    run sh /data/mods/$ID/start.sh start
    pid=$(cat "$R/data/enginex/mods-state/$ID/helper.pid")
    grep -q "enginex-mod-helper-$helper" "$R/proc/$pid/cmdline" 2>/dev/null || tr '\0' ' ' <"$R/proc/$pid/cmdline"
    run /data/mods/$ID/bin/enginex-mod-helper-$helper "$ID" health-once /data/mods/$ID && echo "health OK ($helper, pid $pid)"
    run sh /data/mods/$ID/start.sh stop
    [ ! -e "$R/data/enginex/mods-state/$ID/helper.pid" ] || { echo "FAIL pid file left"; exit 1; }
    [ ! -d "$R/proc/$pid" ] || grep -q '^State:.*Z' "$R/proc/$pid/status" || { echo "FAIL helper still running"; exit 1; }
    echo "stop OK"
fi
EOS
    then
        echo "PASS $id ($ARCH): $(grep -h 'uname -m\|health OK' "$out" | tr '\n' ' ')"
    else
        echo "FAIL $id ($ARCH):"; sed 's/^/    /' "$out"; fail=1
    fi
done
exit $fail
