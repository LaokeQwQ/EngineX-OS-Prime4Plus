#!/bin/bash
# Sandbox only, build host (aarch64 that also runs armhf), never ships. #511: EngineX's Stems effects on the pads, in the real 5.4.0 Engine.
# Engine (stock rootfs, this checkout's UI hook and UI pack) loads a track made of four known parts, renders its Stems through a stand-in
# processor that answers with exactly those parts (stem-fx-parts.go), and plays it on a sound card that records every sample
# (../shadow-twin/alsa_null_fixture.c, SBX_PCM). stem-fx-driver.py presses the pads and measures each part in the recording.
#   bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> <board> ...      (root, under the host's enginex-run sandbox slot)
# Boards: JP07 JP08 JP13 JP14 JP11 JC11 JC16 NH08 (first generation), JP20 JP21 JC11S JP11S NH08S NH10 (32-bit second generation), JP24 RMZ2 (64-bit: the case `live`, the FX pads there are
# Engine's own; and `slow`, `mutes`, `monkey`, `solo`, but no Stems can be made there, so a 32-bit board has to run in the work directory first: its drive,
# with its Stems, is kept). RMZ2 plays with its platter motors off: with them on its decks wait for the platters, and there are none here.
# Output per board in <work-dir>/<board>/: results.txt (PASS / FAIL / INFO lines), shots/*.png, *.wav (what the deck played), engine.log.
# The work directory keeps the unpacked rootfs images, the programs, the pack and the rendered Stems, so a second run starts at once.
#   SFX_CASES='...'      cases to run (default: all, see stem-fx-driver.py)
#   SFX_PREPARE=1        only prepare <work-dir> (needs no sandbox slot)
#   SFX_HOLD=1           no scenario: keep the sandbox up until <work-dir>/<board>/stop exists (drive it from inside its network namespace with
#                        stem-fx-driver.py --js '<expression>'); SFX_HOLD=after does it after the scenario, SFX_HOLD=fail only when that failed
#   SFX_NO_DRAW=1        the screen is not painted: much faster on a busy host, but no screenshots
#   SFX_REPO=<checkout>  take the hook, the pack and stream-sync from another checkout (fail-before runs)
#   SFX_PRELOAD=<so>     one more library for Engine, for a trace; SFX_SETTINGS='key=value\n...' extra settings.conf lines
#   SFX_PANEL64=1        the 64-bit boards get their panel too (custom-pads-driver.py); without it their pads are pressed in the probe
#   SFX_SLOW=<ms>        every read of a Stems file takes that long, while the case `slow` runs (stem-fx-slow.c)
#   SFX_DRIVER=<py>      another driver than stem-fx-driver.py (gig-driver.py: a set on four decks; sync-land-driver.py: two decks in Sync); SFX_SONGS=<folder>  its songs, put on the drive
#   SFX_STICK=<dir>      the drive is a copy of this directory instead of the work directory's own; SFX_BEFORE='<command>' is run in the unit's root before
#                        Engine starts (rb-bridge taking over a rekordbox stick: /mnt/ex/rb-bridge --mount-path /media/STICK)
#   SFX_STICK_FS=<vfat|exfat|ext4>  the drive has this file system, on an image of 1 GB, instead of being a directory in memory
#   SFX_NETNS=<name>     run in this network namespace (ip netns) instead of an own, empty one: two units on one cable; SFX_UNIT=<digit> tells their
#                        identities apart, SFX_PPM=<n> makes this unit's sound card run faster by so many millionths
#   SFX_KEEP=<dir>       Engine's own data (its id on the network, its settings, its library) lies there and lasts over a second start, as on a unit
#   SFX_TAG=<text>       added to the name of a board's output directory, so that two runs can share one work directory
#   SFX_STOCK=1          the official software: only the probe in the pack, and every hook feature but what the sandbox itself needs is off
#   SFX_DISPLAYS=1       the displays in the jog wheels are there too, and what they are sent is kept (wheel-cover-driver.py, <board>/wheel-display.bin)
#   SFX_ARGS='<options>' more start options for Engine: '-simulateMixer 4' makes it an X1850 on the network (connect-mixer-sandbox.py)
#   SFX_SECONDS (default 600) caps one board; SFX_LOG sets QT_LOGGING_RULES
#   SFX_TRACK_SECONDS (default 120) how long the test track is; a work directory keeps the one it was made with
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
REPO=${SFX_REPO:-$(cd "$HERE/../.." && pwd)}
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
LAB=${ENGINEX_LAB:-$legacy_lab}
W=$(realpath -m "${1:?work directory required}")
PORT=9120

# kind, image, sound card name, its outputs and inputs, screen
board_spec() {
    case "$1" in
        JP07 | JP08) echo 'gen1|fw-5.4.0/SC5000|JP07|4|2|1280x800' ;; # the SC5000M's Engine looks for the SC5000's sound card, too
        JP13 | JP14) echo 'gen1|fw-5.4.0/SC6000|JP07|4|2|1280x800' ;; # their Engine looks for the SC5000's sound card
        JP11) echo 'gen1|fw-5.4.0/PRIMEGO|JP11|8|2|1280x800' ;;
        JC11) echo 'gen1|fw-5.4.0/PRIME4|PRIME 4 Audio|8|2|1280x800' ;;
        NH08) echo 'gen1|fw-5.4.0/MIXSTREAMPRO|NH08|4|2|1280x800' ;; # its Engine writes four channels: with eight, half of every recorded block was not sound
        JP21) echo 'gen2|fw-5.4.0/SCLIVE4|JP21|8|2|1280x800' ;;
        JC11S) echo 'gen2|fw-5.4.0-gen2/PRIME4PLUS|PRIME 4 Audio|8|2|1280x800' ;; # the name both PRIME 4 Engines look for; without it no deck loads
        NH10) echo 'gen2|fw-5.4.0-gen2/MIXSTREAMPROGO|NH10|8|2|1280x800' ;;
        JC16) echo 'gen1|fw-5.4.0/PRIME2|JC16|8|2|1280x800' ;;
        JP20) echo 'gen2|fw-5.4.0/SCLIVE2|JP20|8|2|1280x800' ;;
        JP11S) echo 'gen2|fw-5.4.0-gen2/PRIMEGOPLUS|JP11|8|2|1280x800' ;;
        NH08S) echo 'gen2|fw-5.4.0-gen2/MIXSTREAMPROPLUS|NH08|4|2|1280x800' ;;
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
    mkdir -p "$W/bin" "$W/bin64"
    once() { [ -f "$W/$1.ok" ] || { "$@" && : > "$W/$1.ok"; }; }
    go_env() { [ ! -f /etc/profile.d/buildtools.sh ] || . /etc/profile.d/buildtools.sh; export GOOS=linux CGO_ENABLED=0 GOARCH=$1 GOARM=7; }
    pack() { rm -rf "$W/packs"; python3 "$REPO/tools/ui-mod/build_packs.py" --release --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log" 2>&1; }
    fixtures() { # the programs that stand around Engine: <directory> <compiler>
        "$2" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/$1/alsa.so" "$HERE/../shadow-twin/alsa_null_fixture.c" -ldl -lpthread
        "$2" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/$1/identity.so" "$HERE/cc-fit-identity.c"
        "$2" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/$1/ctlseq.so" "$HERE/controller-seq-fixture.c" -ldl -lpthread
        "$2" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/$1/slow.so" "$HERE/stem-fx-slow.c" -ldl
    }
    hook() { CROSS=$2 OUT=$W/$1/libengine-ui-hook.so sh "$REPO/tools/ui-mod/build.sh" > "$W/$1-hook.log" 2>&1; }
    suite() { (go_env "$2"; cd "$REPO"; go build -trimpath -ldflags="-s -w" -o "$W/$1/enginex-suite" ./cmd/enginex-suite); }
    parts() { (go_env "$2"; go build -trimpath -o "$W/$1/stem-fx-parts" "$HERE/stem-fx-parts.go"; "$W/$1/stem-fx-parts" wav "$W/parts.wav" "${SFX_TRACK_SECONDS:-120}"; "$W/$1/stem-fx-parts" other "$W/other.wav" 60); }
    fixtures64() { fixtures bin64 gcc; }
    hook64() { hook bin64 ''; }
    suite64() { suite bin64 arm64; }
    parts64() { parts bin64 arm64; }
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
else: data = gzip.decompress(payload)
out.write_bytes(data)
PY
        mv "$W/$1.part" "$W/$1.ext2"
    }
    jobs=()
    kinds=$(for b in "$@"; do board_spec "$b" | cut -d'|' -f1; done)
    (set -e; once pack) & jobs+=($!)
    # A song is written by whichever of the two builds its generator first, then by the other: the same bytes.
    if [[ $kinds == *gen* ]]; then
        (set -e; once fixtures bin arm-linux-gnueabihf-gcc) & jobs+=($!); (set -e; once hook bin arm-linux-gnueabihf-) & jobs+=($!)
        (set -e; once suite bin arm) & jobs+=($!); (set -e; once parts bin arm) & jobs+=($!)
    fi
    if [[ $kinds == *az04* ]]; then for f in fixtures64 hook64 suite64 parts64; do (set -e; once $f) & jobs+=($!); done; fi
    for b in "$@"; do (set -e; rootfs "$b") & jobs+=($!); done
    for j in "${jobs[@]}"; do wait "$j" || { echo "FAIL preparing the sandbox (see $W/*.log)" >&2; exit 1; }; done
    [ "${SFX_PREPARE:-0}" != 1 ] || { echo "prepared $W"; exit 0; }
    rc=0
    for b in "$@"; do
        o=$W/$b${SFX_TAG:-}
        rm -rf --one-file-system "$o"
        mkdir -p "$o/shots"
        net=(unshare -n); [ -z "${SFX_NETNS:-}" ] || net=(ip netns exec "$SFX_NETNS")
        timeout --kill-after=10 "${SFX_SECONDS:-600}" "${net[@]}" unshare -m -p -f --kill-child bash "$0" "$W" --inner "$b" || { rc=1; echo "FAIL $b" >> "$o/results.txt"; }
        rm -rf --one-file-system "$o/upper" "$o/work" "$o/root" "$o/lower"
        echo "==== $b${SFX_TAG:-}"
        cat "$o/results.txt" 2>/dev/null || true
    done
    exit $rc
fi

# ---- one board, in private mount, network and PID namespaces ----
b=${3:?board required}
IFS='|' read -r kind _ card outs ins screen < <(board_spec "$b")
clock=44100; case "$b" in JP07 | JP08 | JP13 | JP14) clock=48000 ;; esac # the rate Engine opens the board's sound card with
O=$W/$b${SFX_TAG:-} L=$O/lower R=$O/root B=$W/bin
[ "$kind" != az04 ] || { B=$W/bin64; clock=48000; }
mount --make-rprivate /
ip link set lo up
mkdir -p "$L" "$R" "$O/upper" "$O/work"
mount -o loop,ro "$W/$b.ext2" "$L"
mount -t overlay overlay -o "lowerdir=$L,upperdir=$O/upper,workdir=$O/work" "$R"
for d in tmp run dev data sys var mnt; do mkdir -p "$R/$d"; mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache" "$R/var/lib/dbus" "$R/run/dbus" "$R/run/enginex" "$R/tmp/home" "$R/tmp/shots" \
    "$R/dev/shm" "$R/dev/pts" "$R/dev/dri" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu"
ln -sf volatile/tmp "$R/var/tmp"; ln -sf volatile/log "$R/var/log"; ln -sf ../run "$R/var/run"; ln -sf ../run/lock "$R/var/lock"
printf '%s234567890abcdef1234567890abcdef\n' "${SFX_UNIT:-1}" > "$R/var/lib/dbus/machine-id"
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
mount --bind /dev/dri "$R/dev/dri"
for d in class devices bus; do mkdir -p "$R/sys/$d"; mount --bind -o ro "/sys/$d" "$R/sys/$d"; done
mount -t tmpfs tmpfs "$R/sys/class/power_supply" # mains power and a full battery, or a PRIME GO powers off
mkdir -p "$R/sys/class/power_supply/az01-ac-power" "$R/sys/class/power_supply/sbs-3-000b"
echo Mains > "$R/sys/class/power_supply/az01-ac-power/type"; echo 1 > "$R/sys/class/power_supply/az01-ac-power/online"
echo Battery > "$R/sys/class/power_supply/sbs-3-000b/type"; echo Full > "$R/sys/class/power_supply/sbs-3-000b/status"
echo 1 > "$R/sys/class/power_supply/sbs-3-000b/present"
echo 100 > "$R/sys/class/power_supply/sbs-3-000b/capacity"
lower=$(echo "$b" | tr A-Z a-z)
printf '%s\0' "$b" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
second=; case "$b" in JP21 | NH10) second='inmusic,az05\0' ;; JC11S) second='inmusic,az01\0' ;; esac
soc=rk3288; [ "$kind" != az04 ] || soc=rk3588
printf "inmusic,$lower\0${second}rockchip,$soc\0" > "$R/sys/firmware/devicetree/base/compatible"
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
printf '{"device": "/dev/dri/%s", "headless": "%s", "hwcursor": false}\n' "${SFX_DRM_CARD:-card0}" "$screen" > "$O/screen.json"
for c in "$R"/usr/Engine/ScreenConfiguration/{Default,"$b"}/ScreenConfiguration.json; do [ ! -f "$c" ] || mount --bind "$O/screen.json" "$c"; done

mkdir -p "$R/mnt/ex" "$R/usr/local/bin" "$R/data/enginex/ui/packs" "$R/data/enginex/state" "$R/data/enginex/cache/engine" "$R/data/enginex/bundle/bin" \
    "$R/data/enginex/stream-save" "$R/data/enginex/Stream" "$R/data/music" "$R/media"
mount -t tmpfs tmpfs "$R/media"; mkdir "$R/media/STICK"
# A drive is a mount: the hook makes no library for a plain folder under /media.
mount -t tmpfs tmpfs "$R/media/STICK"
[ -z "${SFX_KEEP:-}" ] || { mkdir -p "$SFX_KEEP/data" "$SFX_KEEP/home" "$R/data/AppDataUser"; mount --bind "$SFX_KEEP/data" "$R/data/AppDataUser"; mount --bind "$SFX_KEEP/home" "$R/tmp/home"; }
cp "$B"/*.so "$B/enginex-suite" "$B/stem-fx-parts" "$R/mnt/ex/"
for d in /usr/local/bin /data/enginex/bundle/bin; do # where the first and the second generation have it
    printf '#!/bin/sh\nexec /mnt/ex/stem-fx-parts stems-processor "$@"\n' > "$R$d/stems-processor"; chmod 755 "$R$d/stems-processor"
done
preload=/mnt/ex/alsa.so:/mnt/ex/libengine-ui-hook.so
# SFX_CARD_LAST=1: the sound card below the hook, as on a unit, so that what the hook does on the way to the card (PHONO, Line levels) is recorded.
# SFX_CARD_NAMES=1 (with it): its streams are called what they were opened as, as on a unit; the hook knows the converter by that.
[ "${SFX_CARD_LAST:-0}" != 1 ] || preload=/mnt/ex/libengine-ui-hook.so:/mnt/ex/alsa.so
# SFX_NO_CAPTURE=1: a card without an input, as the players have it (with one, Engine leaves out their 96 kHz stage). SFX_CARD_CLOCK=0: the card runs
# at the rate Engine opens it with.
[ -z "${SFX_CARD_CLOCK:-}" ] || clock=$SFX_CARD_CLOCK
[ "$kind" = gen1 ] || preload=/mnt/ex/identity.so:$preload
panel=
# Not JP14 or JP08: their panel also names the firmware of the platter motor, the stand-in does not, and Engine quits to update it.
if [ "$b" != JP14 ] && [ "$b" != JP08 ] && { [ "$kind" != az04 ] || [ "${SFX_PANEL64:-0}" = 1 ]; }; then # the panel's MIDI: the board's own controller file gets the pads as notes
    preload=$preload:/mnt/ex/ctlseq.so
    panel=$(python3 -I "$HERE/panel_identity.py" "$R" "$b")
fi
mixer=() # the PRIME 4s' mixer hardware, on a MIDI port of its own
case $b in JC11|JC11S) mixer=(CTLSEQ_MIXER_IDENTITY="$(python3 -I "$HERE/panel_identity.py" "$R" "$b" Mixer)" CTLSEQ_CLIENT_NAME="PRIME 4 Control Surface" CTLSEQ_PORT_NAME="PRIME 4 Control Surface MIDI 1") ;; esac
if [ "${SFX_DISPLAYS:-0}" = 1 ]; then
    n=0; while IFS= read -r line; do n=$((n + 1)); mixer+=("CTLSEQ_DISPLAY$n=$line"); done < <(python3 -I "$HERE/panel_identity.py" "$R" "$b" Display)
    [ $n -gt 0 ] || { echo "FAIL $b has no display in a jog wheel" >> "$O/results.txt"; exit 1; }
fi
[ -z "${SFX_TRACE:-}" ] || mixer+=(CTLSEQ_TRACE=/tmp/ctlseq-trace.log)
if [ -n "${SFX_SLOW:-}" ]; then cp "$B/slow.so" "$R/mnt/ex/slow.so"; preload=$preload:/mnt/ex/slow.so; fi
if [ -n "${SFX_PRELOAD:-}" ]; then cp "$SFX_PRELOAD" "$R/mnt/ex/extra.so"; preload=$preload:/mnt/ex/extra.so; fi
if [ "$kind" != gen1 ]; then
    mkdir -p "$R/content" "$R/secure-media"; mount -t tmpfs tmpfs "$R/content"; mount -t tmpfs tmpfs "$R/secure-media"
    mkdir -p "$R/secure-media/stems-child-process.sqsh"; : > "$R/content/stems-child-process.sqsh.signed"
    cp "$R/usr/local/bin/stems-processor" "$R/secure-media/stems-child-process.sqsh/"
fi
if [ -n "${SFX_STICK_FS:-}" ]; then # the image has no name once it is mounted: it goes with the sandbox
    truncate -s 1G "$O/stick.img"; "mkfs.$SFX_STICK_FS" "$O/stick.img" > "$O/mkfs.log" 2>&1
    mount -o loop "$O/stick.img" "$R/media/STICK"; rm -f "$O/stick.img"
fi
mkdir -p "$R/media/STICK/music"
ln -s /media/STICK "$R/data/STICK" # Engine finds no drive name here, and calls the track's place "(Unknown)": that is /data for stream-sync
if [ -n "${SFX_STICK:-}" ]; then cp -r --preserve=timestamps "$SFX_STICK/." "$R/media/STICK/"; mkdir -p "$R/media/STICK/music"
elif [ -d "$W/stick" ]; then cp -a "$W/stick/." "$R/media/STICK/" # the drive of an earlier run: analysed, with its Stems
else for n in $(seq 8); do cp "$W/parts.wav" "$R/media/STICK/music/parts-$n.wav"; done; fi
cp "$W/other.wav" "$R/media/STICK/music/other.wav"
[ -z "${SFX_SONGS:-}" ] || cp -n "$SFX_SONGS"/* "$R/media/STICK/music/"
if [ "${SFX_STOCK:-0}" = 1 ]; then
    sed -n 's/^ *X([A-Z0-9_]*, "\([a-z0-9-]*\)").*/\1/p' "$REPO/tools/ui-mod/hook_features.h" | grep -vx -e ui-packs $(printf -- '-e %s ' ${SFX_STOCK_KEEP:-ui-packs}) > "$R/data/enginex/hook-disable.conf"
else cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"; cp -a "$W/packs/icons" "$R/data/enginex/ui/"; fi
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
sed "s/@PORT@/$PORT/" "$HERE/stem-fx-probe.qml" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
printf 'lang=en\nsources=deezer\nscope=\n%b' "${SFX_SETTINGS:-}" > "$R/data/enginex/ui/settings.conf"
# A renderer in the LAN, for Live Stems (case live): as stream-sync finds it, by its state file.
ip addr replace 192.168.77.1/32 dev lo # (a second start in the same network has it already) a loopback address is none in the LAN
"$R/mnt/ex/stem-fx-parts" renderer 192.168.77.1:9130 > "$O/renderer.log" 2>&1 &
printf '{"endpoint":"http://192.168.77.1:9130","backend":"htdemucs","realtime":true,"realtime_protocol":1,"online":true,"checked":"%s"}\n' \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$R/data/enginex/state/stems-lan.json"
if [ "${SFX_STOCK:-0}" = 0 ]; then # #506: as `pre` of the guard does it before each start of Engine on a unit
    cp "$REPO/rootfs-overlay/etc/enginex/engine-ui-guard" "$REPO/rootfs-overlay/usr/libexec/enginex-migration" "$R/mnt/ex/"
    chroot "$R" /bin/sh /mnt/ex/engine-ui-guard mixer-cue > "$O/mixer-cue.log" 2>&1 || true
fi
. "$REPO/tools/az01-packer/deck-root.sh"
deck_root_readonly "$R" # as every deck mounts it (#451)
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$O/dbus.log" 2>&1 || true
chroot "$R" /usr/bin/env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=/tmp/home /mnt/ex/enginex-suite stream-sync --listen :8080 --https-listen "" \
    --state-dir /data/enginex/state --downloads /data/enginex/Stream --cpu 3 --disable-guard --embed-prolink=false --relay-url "" > "$O/stream-sync.log" 2>&1 &
for _ in $(seq 100); do ! curl -sf -o /dev/null http://127.0.0.1:8080/v1/enginex/ui || break; sleep 0.2; done
ln -s enginex-suite "$R/mnt/ex/rb-bridge"
[ -z "${SFX_BEFORE:-}" ] || chroot "$R" /bin/sh -c "$SFX_BEFORE" > "$O/before.log" 2>&1 || { echo "FAIL $b SFX_BEFORE" >> "$O/results.txt"; exit 1; }
chroot "$R" /usr/bin/env -i PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home XDG_CACHE_HOME=/data/enginex/cache/engine \
    LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib LD_PRELOAD="$preload" CTLSEQ_IDENTITY="$panel" "${mixer[@]}" SBX_CARD="$card" SBX_OUT="$outs" SBX_IN="$ins" SBX_CLOCK_HZ="$clock" SBX_CLOCK_PPM="${SFX_PPM:-0}" SBX_PCM=/tmp/pcm.raw SBX_MIC=/tmp/mic.raw SBX_MIC2=/tmp/mic2.raw SBX_NO_CAPTURE="${SFX_NO_CAPTURE:-0}" SBX_NAMES="${SFX_CARD_NAMES:-0}" SBX_NO_DRAW="${SFX_NO_DRAW:-0}" SBX_HEADLESS_VSYNC=1 \
    QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms LIBGL_ALWAYS_SOFTWARE=1 LP_NUM_THREADS=2 QT_LOGGING_RULES="${SFX_LOG:-}" \
    QML_IMPORT_PATH=:/airAssignments::/ControlSurfaceModules QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 ENGINEX_BOOTVID=0 /usr/Engine/Engine -d0 -noSplashScreen -extraDriveDir=/media/STICK ${SFX_ARGS:-} > "$O/engine.log" 2>&1 &
engine=$!
driver=("${SFX_PYTHON:-python3}" "${SFX_DRIVER:-$HERE/stem-fx-driver.py}" --port $PORT --board "$b" --root "$R" --out "$O" --channels "$outs" --engine "$engine")
rc=0
if [ "${SFX_HOLD:-0}" = 1 ]; then
    "${driver[@]}" --serve &
else
    [ "$kind" != az04 ] || SFX_CASES=${SFX_CASES:-live}
    "${driver[@]}" ${SFX_CASES:-} || rc=1
fi
kill -0 "$engine" 2>/dev/null || { echo "FAIL $b Engine is gone" >> "$O/results.txt"; rc=1; }
if [ "${SFX_HOLD:-0}" = 1 ] || [ "${SFX_HOLD:-0}" = after ] || { [ "${SFX_HOLD:-0}" = fail ] && [ $rc = 1 ]; }; then
    [ "${SFX_HOLD}" = 1 ] || "${driver[@]}" --serve &
    while [ ! -e "$O/stop" ] && kill -0 "$engine" 2>/dev/null; do cp -u "$R"/tmp/shots/*.png "$O/shots/" 2>/dev/null || true; sleep 1; done
fi
cp "$R"/tmp/shots/*.png "$O/shots/" 2>/dev/null || true
cp "$R/tmp/wheel-display.bin" "$O/" 2>/dev/null || true
kill -TERM "$engine" 2>/dev/null || true; sleep 1; kill -KILL "$engine" 2>/dev/null || true
if [ -f "$O/stick.ok" ] && [ ! -d "$W/stick" ] && [ -z "${SFX_STICK:-}" ]; then
    rm -rf "$W/stick.part"; cp -a "$R/media/STICK" "$W/stick.part"; mv -T "$W/stick.part" "$W/stick" 2>/dev/null || true
fi
exit $rc
