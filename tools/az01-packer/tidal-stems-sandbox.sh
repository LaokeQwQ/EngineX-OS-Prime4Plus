#!/bin/bash
# Sandbox only, build host (aarch64 that also runs armhf), never ships. #513: Stems on the DJ's own TIDAL rows, end to end in the real
# 5.4.0 Engine. Engine (stock rootfs, this checkout's UI hook and UI pack) talks to this checkout's stream-sync, and stream-sync to a
# stand-in for TIDAL's API, login and media host (tidal-stems-mock.py) with an invented login. tidal-stems-driver.py then does what a DJ
# does, with real touch events: opens TIDAL, swipes the rows, taps Stems, waits for the render, loads the row again.
#   bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> <board> ...      (root, under the host's enginex-run sandbox slot)
# Boards: JP07 JP13 JC11 NH08 (first generation), JP21 NH10 JC11S (32-bit second generation), JP24 RMZ2 (64-bit).
# Output per board in <work-dir>/<board>/: results.txt (PASS / FAIL / INFO lines), shots/*.png, engine.log, stream-sync.log, tidal.log.
# The work directory keeps the unpacked rootfs images, the programs and the pack, so a second run starts at once; delete it when done.
#   TIDAL_CASES='rows plain encrypted small marks loads elsewhere player'   cases to run (default: all, see tidal-stems-driver.py)
#                         'delete' (Delete Stems of streamed songs, #545) runs only when it is named
#                         'twins' runs only when it is named: it plugs in a second drive, CARD. So does 'soak': TIDAL_LOADS streamed
#                         loads in a row, measured by ui-soak-trace.c, which TIDAL_TRACE=1 puts in (<board>/soak.tsv and qt.tsv)
#                         'gain' too: Track Gain on Load of a streamed track, with TIDAL_SETTINGS='track_gain=-3'
#   TIDAL_PREPARE=1       only prepare <work-dir> (needs no sandbox slot), so the runs themselves are short
#   TIDAL_HOLD=1          no scenario: keep the sandbox up until <work-dir>/<board>/stop exists; creating
#                         <work-dir>/<board>/restart starts Engine again (drive it from inside its network namespace with
#                         tidal-stems-driver.py --js '<expression>')
#   TIDAL_OLDER_LOGIN=1   the gateway starts with the login it had before the stock Engine renewed it at TIDAL (a second-generation start):
#                         its tokens are dead, Engine's own are good. The dead grant must not be sent.
#   TIDAL_REPO=<checkout> take the hook, the pack and stream-sync from another checkout (fail-before runs)
#   TIDAL_CARD=<name>     name of the null sound card; TIDAL_SECONDS (default 1200) caps one board; TIDAL_LOG sets QT_LOGGING_RULES
#   TIDAL_HOLD=fail       run the scenario, and stay up as with TIDAL_HOLD=1 only when something failed
#   TIDAL_DRIVER=<file>   another scenario in the same sandbox (preview-sound-sandbox.sh)
#   TIDAL_STICK=<image>   a FAT32 image (Engine refuses an ext4 drive) to plug in as STICK (each board gets its own copy); TIDAL_STICK_BPS=<bytes/s> caps what Engine and stream-sync read from it together
#   TIDAL_STOCK=1         stock's own screens: the pack holds nothing but the probe; TIDAL_SETTINGS=<lines> goes into settings.conf
#   TIDAL_MEDIA_DELAY=<s> the stand-in's media host answers this late
#   TIDAL_SONG=<s>        length of the test songs (they stay in <work-dir>, so another length needs another directory)
#   TIDAL_COVERS=1        the stand-in Deezer's songs have covers, from the server of wheel-cover-world.sh
#   TIDAL_WORLD=<file>    sourced before stream-sync starts: sets WORLD (where the services are), sync_args, and may seed $R. In hold mode
#                         <board>/restart-sync starts stream-sync again, and <board>/restart-deck both it and Engine
# On a 64-bit board the deck's signed Stems processor (on its /content partition) is not in any image: the suite's own stands in for it.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
REPO=${TIDAL_REPO:-$(cd "$HERE/../.." && pwd)}
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
LAB=${ENGINEX_LAB:-$legacy_lab}
W=$(realpath -m "${1:?work directory required}")
PORT=9100 SONG=${TIDAL_SONG:-24} # seconds: Stems take about as long as the song

# kind, image, sound card name, its outputs and inputs, screen
board_spec() {
    case "$1" in
        JP07) echo 'gen1|fw-5.4.0/SC5000|JP07|4|2|1280x800' ;;
        JP13) echo 'gen1|fw-5.4.0/SC6000|JP07|4|2|1280x800' ;; # its sound card has the SC5000's name
        JC11) echo 'gen1|fw-5.4.0/PRIME4|PRIME 4 Audio|8|2|1280x800' ;;
        NH08) echo 'gen1|fw-5.4.0/MIXSTREAMPRO|NH08|8|2|1280x800' ;;
        JP21) echo 'gen2|fw-5.4.0/SCLIVE4|JP21|8|2|1280x800' ;;
        JP11S) echo 'gen2|fw-5.4.0-gen2/PRIMEGOPLUS|JP11|8|2|1280x800' ;; # PRIME GO+, the SC LIVE 4 family's program
        NH10) echo 'gen2|fw-5.4.0-gen2/MIXSTREAMPROGO|NH10|8|2|1280x800' ;;
        JC11S) echo 'gen2|fw-5.4.0-gen2/PRIME4PLUS|PRIME 4 Audio|8|2|1280x800' ;; # the name both PRIME 4 Engines look for; without it no deck loads
        JP24) echo 'az04|fw-5.4.0-gen2/PRIME4G2|JP24|8|8|1280x800' ;;
        RMZ2) echo 'az04|fw-5.4.0-gen2/SYSTEMONE|RMZ2|8|8|800x1280' ;;
        *) echo "unsupported board $1" >&2; return 1 ;;
    esac
}

if [ "${2:-}" != --inner ]; then
    shift
    [ $# -gt 0 ] || { echo "a board is required" >&2; exit 2; }
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    for b in "$@"; do board_spec "$b" > /dev/null; done
    mkdir -p "$W/bin"
    song() { # name, pitch: TIDAL's, and another one for Deezer
        [ ! -f "$W/$1.flac" ] || [ ! -f "$W/$1.mp4" ] || return 0
        python3 -I "$HERE/tidal-stems-tone.py" "$W/$1.wav" $SONG "$2"
        ffmpeg -loglevel error -y -i "$W/$1.wav" -map_metadata -1 -c:a aac -b:a 256k -movflags +faststart "$W/$1.mp4"
        ffmpeg -loglevel error -y -i "$W/$1.wav" -c:a flac "$W/$1.part.flac"
        mv "$W/$1.part.flac" "$W/$1.flac"
    }
    pack() {
        [ ! -f "$W/packs.ok" ] || return 0
        rm -rf "$W/packs"
        python3 "$REPO/tools/ui-mod/build_packs.py" --release --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log" 2>&1
        : > "$W/packs.ok"
    }
    programs() { # armhf | arm64
        local B=$W/bin/$1 cc=gcc goarch=arm64
        [ ! -f "$B.ok" ] || return 0
        mkdir -p "$B"
        [ "$1" = arm64 ] || { cc=arm-linux-gnueabihf-gcc; goarch=arm; }
        "$cc" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$B/alsa.so" "$HERE/../shadow-twin/alsa_null_fixture.c" -ldl -lpthread
        "$cc" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$B/identity.so" "$HERE/cc-fit-identity.c"
        "$cc" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$B/qtlog.so" "$HERE/ui-monkey-log.c" -ldl -lpthread
        "$cc" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$B/soaktrace.so" "$HERE/ui-soak-trace.c" -ldl -lpthread
        # The hook only starts when LD_PRELOAD names libengine-ui-hook.so.
        CROSS=${cc%gcc} OUT=$B/libengine-ui-hook.so sh "$REPO/tools/ui-mod/build.sh" > "$B-hook.log" 2>&1
        (cd "$REPO"; [ ! -f /etc/profile.d/buildtools.sh ] || . /etc/profile.d/buildtools.sh
         GOOS=linux GOARCH=$goarch GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$B/enginex-suite" ./cmd/enginex-suite)
        : > "$B.ok"
    }
    rootfs() { # board
        local kind image
        [ ! -f "$W/$1.ext2" ] || return 0
        IFS='|' read -r kind image _ < <(board_spec "$1")
        if [ "$kind" = gen1 ]; then
            rm -rf "$W/$1-image"
            python3 "$HERE/az01_packer.py" unpack "$LAB/$image-5.4.0-Update.img" --output "$W/$1-image" > "$W/$1-unpack.log"
            mv "$W/$1-image/rootfs.ext2" "$W/$1.ext2"
            rm -rf "$W/$1-image"
            return 0
        fi
        python3 - "$HERE" "$LAB/$image-5.4.0-Update.img" "$W/$1.part" <<'PY'
import gzip, importlib.util, lzma, subprocess, sys
from pathlib import Path
here, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', here/'az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
with open(image, 'rb') as f:
    r = next(r for r in az0x.parse_header(f.read(az0x.HEADER_SIZE))['records'] if r['name'] == 'rootfs')
    f.seek(r['offset']); payload = f.read(r['size'])
if payload.startswith(b'\xfd7zXZ\0'): data = lzma.decompress(payload)
elif payload.startswith(b'\x28\xb5\x2f\xfd'): data = subprocess.run(['zstd', '-dc'], input=payload, capture_output=True, check=True).stdout
elif payload.startswith(b'\x1f\x8b'): data = gzip.decompress(payload)
else: data = payload
out.write_bytes(data)
PY
        mv "$W/$1.part" "$W/$1.ext2"
    }
    # Everything a run needs once, side by side: the test song, the pack, the programs of each architecture asked for, each rootfs.
    jobs=()
    (set -e; song plain 1) & jobs+=($!)
    (set -e; song deezer 1.5) & jobs+=($!)
    (set -e; pack) & jobs+=($!)
    for arch in armhf arm64; do
        for b in "$@"; do
            kind=$(board_spec "$b"); kind=${kind%%|*}
            if { [ "$arch" = arm64 ] && [ "$kind" = az04 ]; } || { [ "$arch" = armhf ] && [ "$kind" != az04 ]; }; then
                (set -e; programs "$arch") & jobs+=($!)
                break
            fi
        done
    done
    for b in "$@"; do (set -e; rootfs "$b") & jobs+=($!); done
    for j in "${jobs[@]}"; do wait "$j" || { echo "FAIL preparing the sandbox (see $W/*.log, $W/bin/*.log)" >&2; exit 1; }; done
    [ "${TIDAL_PREPARE:-0}" != 1 ] || { echo "prepared $W"; exit 0; }
    rc=0
    for b in "$@"; do
        rm -rf --one-file-system "$W/$b"
        mkdir -p "$W/$b/shots"
        export TIDAL_CGROUP=/sys/fs/cgroup/enginex-stick-$$-$b
        [ -z "${TIDAL_STICK_BPS:-}" ] || mkdir "$TIDAL_CGROUP"
        timeout --kill-after=10 "${TIDAL_SECONDS:-1200}" unshare -m -n -p -f --kill-child bash "$0" "$W" --inner "$b" || { rc=1; echo "FAIL $b" >> "$W/$b/results.txt"; }
        for _ in 1 2 3 4 5; do [ -d "$TIDAL_CGROUP" ] && ! rmdir "$TIDAL_CGROUP" 2>/dev/null && sleep 1 || break; done # once its processes are gone
        rm -rf --one-file-system "$W/$b/upper" "$W/$b/work" "$W/$b/root" "$W/$b/lower"
        echo "==== $b"
        cat "$W/$b/results.txt"
    done
    exit $rc
fi

# ---- one board, in private mount, network and PID namespaces ----
b=${3:?board required}
IFS='|' read -r kind _ card outs ins screen < <(board_spec "$b")
O=$W/$b L=$W/$b/lower R=$W/$b/root
B=$W/bin/armhf; [ "$kind" != az04 ] || B=$W/bin/arm64
mount --make-rprivate /
ip link set lo up
mkdir -p "$L" "$R" "$O/upper" "$O/work"
mount -o loop,ro "$W/$b.ext2" "$L"
mount -t overlay overlay -o "lowerdir=$L,upperdir=$O/upper,workdir=$O/work" "$R"
for d in tmp run dev data sys var mnt; do mkdir -p "$R/$d"; mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache" "$R/var/lib/dbus" "$R/run/dbus" "$R/tmp/home" "$R/tmp/shots" \
    "$R/dev/shm" "$R/dev/pts" "$R/dev/dri" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu"
ln -sf volatile/tmp "$R/var/tmp"; ln -sf volatile/log "$R/var/log"; ln -sf ../run "$R/var/run"; ln -sf ../run/lock "$R/var/lock"
printf '1234567890abcdef1234567890abcdef\n' > "$R/var/lib/dbus/machine-id"
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
mount --bind /dev/dri "$R/dev/dri"
for d in class devices bus; do mkdir -p "$R/sys/$d"; mount --bind -o ro "/sys/$d" "$R/sys/$d"; done
# Mains power and a full battery: without them the models that have one (PRIME GO, Mixstream Pro Go) take it for empty and power off.
mount -t tmpfs tmpfs "$R/sys/class/power_supply"
mkdir -p "$R/sys/class/power_supply/az01-ac-power" "$R/sys/class/power_supply/sbs-3-000b"
echo 1 > "$R/sys/class/power_supply/az01-ac-power/online"
echo 1 > "$R/sys/class/power_supply/sbs-3-000b/present"
echo 100 > "$R/sys/class/power_supply/sbs-3-000b/capacity"
lower=$(echo "$b" | tr A-Z a-z)
printf '%s\0' "$b" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
second=; case "$b" in JP21|NH10) second='inmusic,az05\0' ;; JC11S) second='inmusic,az01\0' ;; esac
printf "inmusic,$lower\0${second}rockchip,rk3288\0" > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc proc "$R/proc"
irqs=41
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$O/interrupts"
if [ "$kind" = az04 ]; then
    irqs='41 42 43'
    printf ' 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' >> "$O/interrupts"
fi
mount --bind "$O/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq" # Engine writes affinities: never the host's
for n in $irqs; do mkdir -p "$R/proc/irq/$n"; printf 'f\n' > "$R/proc/irq/$n/smp_affinity"; printf '0-3\n' > "$R/proc/irq/$n/smp_affinity_list"; done
printf '{"device": "/dev/dri/%s", "headless": "%s", "hwcursor": false}\n' "${TIDAL_DRM_CARD:-card0}" "$screen" > "$O/screen.json"
for c in "$R"/usr/Engine/ScreenConfiguration/{Default,"$b"}/ScreenConfiguration.json; do [ ! -f "$c" ] || mount --bind "$O/screen.json" "$c"; done

# EngineX as on a deck: the programs, the pack, the settings with TIDAL as the open source, and the DJ's TIDAL login (the stand-in's).
mkdir -p "$R/mnt/ex" "$R/usr/local/bin" "$R/data/enginex/ui/packs" "$R/data/enginex/state" "$R/data/enginex/cache/engine" "$R/data/enginex/bundle/bin" \
    "$R/data/enginex/stream-save" "$R/data/enginex/Stream" "$R/media"
mount -t tmpfs tmpfs "$R/media"; mkdir "$R/media/STICK"
# A drive is a mount: the hook makes no library for a plain folder under /media.
mount -t tmpfs tmpfs "$R/media/STICK"
drives=(-extraDriveDir=/media/STICK)
case " ${TIDAL_CASES:-} " in *" twins "*) mkdir "$R/media/CARD"; mount -t tmpfs tmpfs "$R/media/CARD"; drives+=(-extraDriveDir=/media/CARD) ;; esac
cg=
if [ -n "${TIDAL_STICK:-}" ]; then
    cp --sparse=always "$TIDAL_STICK" "$O/stick.img"
    loop=$(losetup --find --show "$O/stick.img")
    mount "$loop" "$R/media/STICK"; losetup -d "$loop" # gone with the last mount
    if [ -n "${TIDAL_STICK_BPS:-}" ]; then
        blockdev --setra 256 "$loop" # as a deck's USB drive (128 KB)
        cg=$TIDAL_CGROUP
        echo "$(cat "/sys/class/block/${loop##*/}/dev") rbps=$TIDAL_STICK_BPS" > "$cg/io.max"
    fi
fi
cp "$B/alsa.so" "$B/identity.so" "$B/libengine-ui-hook.so" "$B/enginex-suite" "$R/mnt/ex/"
for d in /usr/local/bin /data/enginex/bundle/bin; do # where the first and the second generation have it
    printf '#!/bin/sh\nexec /mnt/ex/enginex-suite stems-processor "$@"\n' > "$R$d/stems-processor"; chmod 755 "$R$d/stems-processor"
done
preload=/mnt/ex/alsa.so:/mnt/ex/libengine-ui-hook.so
[ "$kind" = gen1 ] || preload=/mnt/ex/identity.so:$preload
trace=()
if [ "${TIDAL_TRACE:-0}" = 1 ]; then
    cp "$B/qtlog.so" "$B/soaktrace.so" "$R/mnt/ex/"; preload=/mnt/ex/soaktrace.so:/mnt/ex/qtlog.so:$preload
    trace=(UIMONKEY_LOG=/tmp/qt.tsv UIMONKEY_SNAP=/tmp/soak.tsv)
fi
if [ "$kind" != gen1 ]; then
    mkdir -p "$R/content" "$R/secure-media"; mount -t tmpfs tmpfs "$R/content"; mount -t tmpfs tmpfs "$R/secure-media"
    mkdir -p "$R/secure-media/stems-child-process.sqsh"; : > "$R/content/stems-child-process.sqsh.signed"
    cp "$R/usr/local/bin/stems-processor" "$R/secure-media/stems-child-process.sqsh/"
fi
[ "${TIDAL_STOCK:-0}" = 1 ] || { cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"; cp -a "$W/packs/icons" "$R/data/enginex/ui/"; }
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
sed "s/@PORT@/$PORT/" "$HERE/tidal-stems-probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
printf 'lang=en\nsources=tidal,deezer\nscope=tidal\nstems_target=%s\n' "${TIDAL_TARGET:-official}" > "$R/data/enginex/ui/settings.conf"
[ -z "${TIDAL_SETTINGS:-}" ] || printf '%b\n' "$TIDAL_SETTINGS" >> "$R/data/enginex/ui/settings.conf"
python3 -I - "$R/data/StreamingAccounts.json" <<'PY'
import json, sys
login = {"provider": "TIDAL", "providerType": "TIDAL", "accessToken": "sandbox-access", "refreshToken": "sandbox-refresh"}
open(sys.argv[1], "w").write(json.dumps({"TIDAL": json.dumps(login)}))
PY
if [ "${TIDAL_OLDER_LOGIN:-0}" = 1 ]; then
    printf '{"accessToken":"older-access","refreshToken":"older-refresh"}' > "$R/data/enginex/state/tidal-auth.json"
    for t in older-access older-refresh; do printf %s $t | sha256sum | cut -d' ' -f1; done > "$R/data/enginex/state/tidal-login-seen"
    chmod 600 "$R/data/enginex/state/tidal-auth.json" "$R/data/enginex/state/tidal-login-seen"
fi
# Another EngineX service signed in, with an invented login too: Deezer, whose public charts the stand-in has. Nothing leaves the sandbox.
# The files of its songs are on the deck already, as after an earlier play.
for n in 7002 7003 7004; do cp "$W/deezer.flac" "$R/data/enginex/Stream/$n.flac"; done
printf '{"deezer:7002":"7002.flac","deezer:7003":"7003.flac","deezer:7004":"7004.flac"}' > "$R/data/enginex/Stream/.sources.json"
# Numbers from before 1,900,000,000, as a deck keeps them after an update: a song of the Deezer list, and two that are on no list now.
printf '{"next":60,"tracks":[{"id":57,"track":{"id":"7002","provider":"deezer","title":"Charted Track","artist":"Deezer Artist","durationMs":24000}},{"id":58,"track":{"id":"7003","provider":"deezer","title":"This Deck Song","artist":"Bob","durationMs":24000}},{"id":59,"track":{"id":"7004","provider":"deezer","title":"Another Deck Song","artist":"Bob","durationMs":24000}}]}' > "$R/data/enginex/state/gateway-tracks.json"
printf '{"UserID":"513","ARL":"%s"}\n' "$(printf 'a5%.0s' $(seq 96))" > "$R/data/enginex/state/deezer-owner.json"

python3 -I "$HERE/tidal-stems-mock.py" $PORT "$W/plain.flac" "$O/tidal.log" $SONG 2> "$O/mock.err" &
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$O/dbus.log" 2>&1 || true
# Online, for Engine: ConnMan says so and so does the page it checks.
python3 -I "$HERE/fake-connman.py" "$R/run/dbus/system_bus_socket" "$O/connman.log" "$O/network" 2> "$O/connman.err" & # "ready" in <board>/network: an address, but no internet
{ cat "$L/etc/hosts" 2>/dev/null || true; echo '127.0.0.1 ipv4.connman.inmusicbrands.com ipv6.connman.inmusicbrands.com'; } > "$O/hosts"
mount --bind "$O/hosts" "$R/etc/hosts" 2>/dev/null || cp --remove-destination "$O/hosts" "$R/etc/hosts"
WORLD=http://127.0.0.1:$PORT sync_args=()
[ -z "${TIDAL_WORLD:-}" ] || . "$TIDAL_WORLD"
start_sync() {
    chroot "$R" /usr/bin/env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=/tmp/home /mnt/ex/enginex-suite stream-sync --listen :8080 --https-listen "" \
        --state-dir /data/enginex/state --downloads /data/enginex/Stream --cpu 3 --disable-guard --embed-prolink=false --relay-url "" \
        --tidal-api-url "$WORLD" --tidal-auth-url "$WORLD" --deezer-url "$WORLD/deezer" --deezer-gateway-url "$WORLD/deezer/gw" "${sync_args[@]}" >> "$O/stream-sync.log" 2>&1 &
    sync=$!
    [ -z "$cg" ] || echo "$sync" > "$cg/cgroup.procs"
}
start_sync
for _ in $(seq 100); do ! curl -sf -o /dev/null http://127.0.0.1:8080/v1/enginex/ui || break; sleep 0.2; done
# STICK is the DJ's drive (a playlist and the Prepare list live on it); stream-save is EngineX's own, as the deck's start script passes it.
start_engine() {
    chroot "$R" /usr/bin/env -i PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home XDG_CACHE_HOME=/data/enginex/cache/engine \
        LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib LD_PRELOAD="$preload" SBX_CARD="${TIDAL_CARD:-$card}" SBX_OUT="$outs" SBX_IN="$ins" SBX_CLOCK_HZ=48000 SBX_HEADLESS_VSYNC=1 SBX_TRACE="${SBX_TRACE:-}" SBX_NO_DRAW="${SBX_NO_DRAW:-}" \
        QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms LIBGL_ALWAYS_SOFTWARE=1 LP_NUM_THREADS=2 QT_LOGGING_RULES="${TIDAL_LOG:-}" \
        QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 ENGINEX_BOOTVID=0 "${trace[@]}" /usr/Engine/Engine -d0 -noSplashScreen "${drives[@]}" -extraDriveDir=/data/enginex/stream-save > "$O/engine.log" 2>&1 &
    engine=$!
    [ -z "$cg" ] || echo "$engine" > "$cg/cgroup.procs"
}
start_engine
# While the scenario runs, or the sandbox is held: <board>/restart starts Engine again, with the probe as it is now and the stick read anew.
attend() { # until the given command says stop
    while "$@"; do
        cp -u "$R"/tmp/shots/*.png "$O/shots/" 2>/dev/null || true
        if [ -e "$O/restart-sync" ] || [ -e "$O/restart-deck" ]; then
            [ ! -e "$O/restart-deck" ] || { touch "$O/restart"; kill -KILL "$engine" 2>/dev/null || true; }
            kill -KILL "$sync" 2>/dev/null || true
            wait "$sync" 2>/dev/null || true
            start_sync
            rm -f "$O/restart-sync" "$O/restart-deck"
        fi
        if [ -e "$O/restart" ]; then
            kill -KILL "$engine" 2>/dev/null || true
            wait "$engine" 2>/dev/null || true
            rm -f "$R/data/enginex/ui/packs/en/.pack.bin" # the hook's packed copy holds the old probe
            sed "s/@PORT@/$PORT/" "$HERE/tidal-stems-probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
            start_engine
            rm -f "$O/restart"
        fi
        sleep 1
    done
}
held() { [ ! -e "$O/stop" ] && kill -0 "$engine" 2>/dev/null; }
rc=0
if [ "${TIDAL_HOLD:-0}" != 1 ]; then
    python3 -I "${TIDAL_DRIVER:-$HERE/tidal-stems-driver.py}" --port $PORT --board "$b" --root "$R" --out "$O" ${TIDAL_CASES:-} &
    driver=$!
    attend kill -0 "$driver" 2>/dev/null
    wait "$driver" || rc=1
fi
if [ "${TIDAL_OLDER_LOGIN:-0}" = 1 ]; then # Engine asks again after a refusal and may stay signed in all the same, so the refusal itself counts
    if grep -q '/v1/oauth2/token.*"status": 200' "$O/tidal.log" && ! grep -q '/v1/oauth2/token.*"status": 400' "$O/tidal.log"; then
        echo "PASS $b Engine's own grant was sent, not the used-up one" >> "$O/results.txt"
    else
        echo "FAIL $b the gateway sent its used-up grant in place of Engine's" >> "$O/results.txt"; rc=1
    fi
fi
kill -0 "$engine" 2>/dev/null || { echo "FAIL $b Engine is gone" >> "$O/results.txt"; rc=1; }
if [ "${TIDAL_HOLD:-0}" = 1 ] || { [ "${TIDAL_HOLD:-0}" = fail ] && [ $rc = 1 ]; }; then attend held; fi
cp "$R/tmp/soak.tsv" "$R/tmp/qt.tsv" "$O/" 2>/dev/null || true
cp "$R"/tmp/shots/*.png "$O/shots/" 2>/dev/null || true
cp "$R/data/AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/m.db" "$O/m.db" 2>/dev/null || true
(cd "$R/data" && find enginex/Stream enginex/state "AppDataUser/AIR Music Technology/Engine/Engine Library/Stems" -type f -printf '%s %p\n' 2>/dev/null) > "$O/files.txt" || true
kill -TERM "$engine" 2>/dev/null || true; sleep 1; kill -KILL "$engine" 2>/dev/null || true
exit $rc
