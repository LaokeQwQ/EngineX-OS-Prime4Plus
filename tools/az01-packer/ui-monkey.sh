#!/bin/bash
# Sandbox only, ARM build host as root: find on-screen bugs of one board before a DJ does (#499). It runs the board's real 5.4.0
# Engine, walks every page of the screen with the stock UI and with the EngineX pack, and fails on every QML warning,
# TypeError or missing file that only EngineX adds; then a seeded monkey (real touches, swipes, encoder turns, buttons, language
# changes) looks for crashes, stuck dialogs, a screen that no longer answers and growing memory.
#   bash tools/az01-packer/ui-monkey.sh <new-private-dir> <board> [arm ...]
# Arms (default: stock-tour enginex-tour enginex-monkey), one after the other: <ui>-<mode>, ui = stock | enginex | ultra (the Ultra
# mode pack), mode = tour | monkey. enginex-text takes the pages EngineX added or changed through en, zh-Hans, zh-Hant and es,
# with their dialogs: a picture of every screenful, and the report lists cut, overlapping and English text. enginex-lang
# changes the language forty times, to see in memory.tsv whether it gives the memory back. enginex-air (#531) reads deck 1's
# level on the master with the channel fader and the crossfader moved, and follows the Live Stream's title (AIR| and LIVE| lines).
# stock-repro and enginex-repro pull the playlist down and tap "Create Playlist" twelve times. The other arms, stock-* and enginex-*,
# close lists in a hurry (a closed list still slides for 0.4 s): -source picks another source with a playlist open, -back leaves a
# playlist folder while something happens to the list above, -filter leaves Search with a filter open and comes back, -usb changes,
# ejects and pulls USB drives 24 times (UIMONKEY_PAGES=<drive>,<drive>[,<case>] of USB-A USB-B RB-C RB-D; "filter@before": a filter
# was left open in Search), -wait pulls a drive while a row Engine asked for waits for the end of a slide. -drag pulls a drive while
# a finger holds one of its history lists or playlists (UIMONKEY_PAGES=history or playlists). -soak plays an evening in fast motion: UIMONKEY_LOADS (150)
# loads from an Engine drive and a rekordbox stick onto two playing decks, with cues, loops, the Control Center and the layers in
# between; soak.tsv has what Engine holds every ten loads (ui-soak-trace.c), ui_soak_report.py prints the slopes. UIMONKEY_LOADS=0
# leaves the decks playing for UIMONKEY_SECONDS instead (the control); UIMONKEY_PAGES picks parts (load play cc layer).
# Boards: JP07 JP08 JP13 JP14 JC11 JC16 JP11 NH08 (first generation), JP20 JP21 JC11S JP11S
# NH08S NH10 (second generation), JP24 RMZ2 (64-bit).
# <ui>-storm: drives pulled and ejected while a hurried DJ browses; run it through browse-storm.sh.
# UIMONKEY_SEED (1), UIMONKEY_SECONDS (240: random actions after the tour), UIMONKEY_BURST (25 actions per page),
# UIMONKEY_PAGES=<name prefixes, comma-separated>, UIMONKEY_SHOTS=1 (a picture of every page of the tour),
# UIMONKEY_SETTINGS=<extra settings.conf text>, UIMONKEY_POISON=1 (every use of a destroyed object crashes; crash.txt says which
# object, who destroyed it and who asked for it). To reuse earlier builds: UIMONKEY_ROOTFS=<rootfs.ext2>,
# UIMONKEY_PACKS=<build_packs output>, UIMONKEY_SUITE=<enginex-suite for the board>, UIMONKEY_HOOK=<hook for the board>.
# Output: <dir>/<arm>/qt.tsv (every Qt message, whole), engine.log, memory.tsv, shots/, quit-reason (UIMONKEY_KEEP=1 also keeps
# the image and the stand-ins, which are removed at the end); report on stdout, exit 1 on a
# finding. ui_monkey_report.py can be run again on the same directory. Run it in an enginex-run sandbox slot.
. "${ENGINEX_MIGRATION:-$(git rev-parse --show-toplevel)/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
BOARD=${2:?board required}
LAB=$ENGINEX_LAB
image_of() {
    case "$1" in
        JP07) echo gen1 fw-5.4.0/SC5000 ;;
        JP08) echo gen1 fw-5.4.0/SC5000M ;;
        JP13) echo gen1 fw-5.4.0/SC6000 ;;
        JP14) echo gen1 fw-5.4.0/SC6000M ;;
        JC11) echo gen1 fw-5.4.0/PRIME4 ;;
        JC16) echo gen1 fw-5.4.0/PRIME2 ;;
        JP11) echo gen1 fw-5.4.0/PRIMEGO ;;
        NH08) echo gen1 fw-5.4.0/MIXSTREAMPRO ;;
        JP20) echo gen2 fw-5.4.0/SCLIVE2 ;;
        JP21) echo gen2 fw-5.4.0/SCLIVE4 ;;
        JC11S) echo gen2 fw-5.4.0-gen2/PRIME4PLUS ;;
        JP11S) echo gen2 fw-5.4.0-gen2/PRIMEGOPLUS ;;
        NH08S) echo gen2 fw-5.4.0-gen2/MIXSTREAMPROPLUS ;;
        NH10) echo gen2 fw-5.4.0-gen2/MIXSTREAMPROGO ;;
        JP24) echo az04 fw-5.4.0-gen2/PRIME4G2 ;;
        RMZ2) echo az04 fw-5.4.0-gen2/SYSTEMONE ;;
        *) echo "unknown board $1" >&2; return 1 ;;
    esac
}
read -r KIND IMAGE < <(image_of "$BOARD")
[ -n "${KIND:-}" ] || exit 2

if [ "${3:-}" != --inner ]; then
    [ "$(uname -m)" = aarch64 ] || { echo 'native ARM build host (aarch64) required' >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    arms=("${@:3}")
    [ ${#arms[@]} -gt 0 ] || arms=(stock-tour enginex-tour enginex-monkey)
    for arm in "${arms[@]}"; do
        case "$arm" in stock-tour | enginex-tour | ultra-tour | enginex-text | enginex-lang | enginex-air | stock-repro | enginex-repro | stock-source | enginex-source | stock-back | enginex-back | stock-filter | enginex-filter | stock-usb | enginex-usb | stock-wait | enginex-wait | stock-drag | enginex-drag | stock-soak | enginex-soak | stock-monkey | enginex-monkey | ultra-monkey | stock-storm | enginex-storm | ultra-storm) ;;
            *) echo "unknown arm $arm" >&2; exit 2 ;; esac
    done
    mkdir -p "$W"
    if [ -n "${UIMONKEY_ROOTFS:-}" ]; then
        ln -s "$(realpath "$UIMONKEY_ROOTFS")" "$W/rootfs.ext2"
    elif [ "$KIND" = gen1 ]; then
        python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/$IMAGE-5.4.0-Update.img" --output "$W/unpacked" > "$W/unpack.log"
        mv "$W/unpacked/rootfs.ext2" "$W/rootfs.ext2"
        rm -rf "$W/unpacked"
    else
        python3 - "$REPO" "$LAB/$IMAGE-5.4.0-Update.img" "$W/rootfs.ext2" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
payload = b[r['offset']:r['offset']+r['size']]
out.write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
    fi
    if [ -n "${UIMONKEY_PACKS:-}" ]; then
        ln -s "$(realpath "$UIMONKEY_PACKS")" "$W/packs"
    else
        python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"
    fi
    cc=arm-linux-gnueabihf-gcc goarch=arm
    [ "$KIND" != az04 ] || { cc=gcc; goarch=arm64; }
    if [ -n "${UIMONKEY_SUITE:-}" ]; then
        cp "$UIMONKEY_SUITE" "$W/enginex-suite"
    else
        (cd "$REPO" && GOOS=linux GOARCH=$goarch GOARM=7 CGO_ENABLED=0 go build -o "$W/enginex-suite" ./cmd/enginex-suite)
    fi
    # The hook is built from the source under test: the binary in rootfs-overlay is only rebuilt for a release.
    if [ -n "${UIMONKEY_HOOK:-}" ]; then
        cp "$UIMONKEY_HOOK" "$W/libengine-ui-hook.so"
    elif [ "$KIND" = az04 ]; then
        (cd "$REPO/tools/ui-mod" && CROSS= OUT="$W/libengine-ui-hook.so" sh build.sh)
    else
        (cd "$REPO/tools/ui-mod" && OUT="$W/libengine-ui-hook.so" sh build.sh)
    fi
    flags="-O2 -Wall -Wextra -Werror -shared -fPIC"
    $cc $flags -o "$W/identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    $cc $flags -o "$W/ctlseq.so" "$REPO/tools/az01-packer/controller-seq-fixture.c" -ldl -lpthread
    $cc $flags -o "$W/qtlog.so" "$REPO/tools/az01-packer/ui-monkey-log.c" -ldl -lpthread
    $cc $flags -fno-omit-frame-pointer -o "$W/gone.so" "$REPO/tools/az01-packer/ui-monkey-gone.c" -ldl -lpthread
    $cc $flags -o "$W/soaktrace.so" "$REPO/tools/az01-packer/ui-soak-trace.c" -ldl -lpthread
    $cc -O2 -shared -fPIC -Wall -Wextra -o "$W/alsa-null.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    case " ${arms[*]} " in *-storm*) . "$REPO/tools/az01-packer/browse-storm-guest.sh"; storm_build ;; esac
    # Four short tracks (a tone and a click each, 44.1 kHz stereo).
    python3 - "$W/music" <<'PY'
import array, math, sys, wave
from pathlib import Path
d = Path(sys.argv[1]); d.mkdir()
for n in range(1, 5):
    a = array.array('h')
    beat = 44100 * 60 // (118 + 4 * n)
    for i in range(44100 * 45):
        v = int(9000 * math.sin(2 * math.pi * 110 * n * i / 44100)) + (12000 if i % beat < 600 else 0)
        a.append(v); a.append(v)
    with wave.open(str(d / ("uimk-%d.wav" % n)), "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(44100); w.writeframes(a.tobytes())
PY
    # The Demo library with two streamed rows, for the swipe actions (#513).
    debugfs -R "dump \"/usr/Engine/Content/DemoDevice/Engine Library/Database2/m.db\" $W/demo.db" "$W/rootfs.ext2" 2>/dev/null
    case " ${arms[*]} " in *-back*) nested=1 ;; *) nested=0 ;; esac
    python3 -I - "$W/demo.db" $nested <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
uuid, = db.execute('SELECT uuid FROM Information').fetchone()
lists = db.execute('SELECT id FROM Playlist ORDER BY id').fetchall()
# Above the playlists' ids too: the second-generation Demo lists name three tracks their library does not have.
top, = db.execute('SELECT max(id) FROM (SELECT id FROM Track UNION SELECT trackId FROM PlaylistEntity)').fetchone()
streamed = []
for n, service in enumerate(('Beatport', 'TIDAL')):
    uri = 'streaming://%s/Track/%d' % (service, 1000 + n)
    db.execute('INSERT INTO Track(id,length,bpm,bpmAnalyzed,path,filename,title,artist,fileType,isAnalyzed,isAvailable,streamingSource,uri,streamingFlags) '
               "VALUES(?,200,120,120.0,?,?,?,'EngineX','m4a',1,1,?,?,1)", (top + 1 + n, uri, uri, 'Streamed ' + service, service, uri))
    streamed.append(top + 1 + n)
for (playlist,) in lists:   # at the head of each: a list shows few rows on some boards
    old = db.execute('SELECT trackId, databaseUuid FROM PlaylistEntity WHERE listId=? ORDER BY id', (playlist,)).fetchall()
    order = [(t, uuid) for t in streamed] + old
    db.execute('DELETE FROM PlaylistEntity WHERE listId=?', (playlist,))
    first, = db.execute("SELECT seq + 1 FROM sqlite_sequence WHERE name='PlaylistEntity'").fetchone()
    for n, (track, origin) in enumerate(order):
        db.execute('INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(?,?,?,?,?,0)',
                   (first + n, playlist, track, origin, first + n + 1 if n + 1 < len(order) else 0))
if sys.argv[2] == '1':   # the back arms need a playlist folder: the Demo library has none
    add = 'INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) VALUES(?,?,1,0,1700000000,1)'
    folder = db.execute(add, ('UIMK Set', 0)).lastrowid
    for title in ('UIMK One', 'UIMK Two', 'UIMK Three'):
        db.execute(add, (title, folder))
db.commit()
db.execute('VACUUM')
PY
    case " ${arms[*]} " in *-usb* | *-wait* | *-drag*) debugfs -R "dump \"/usr/Engine/Content/DemoDevice/Engine Library/Database2/hm.db\" $W/demo-hm.db" "$W/rootfs.ext2" 2>/dev/null; python3 "$REPO/tools/az01-packer/ui_monkey_drives.py" "$W/demo.db" "$W/music" "$W/drives" ;; esac
    # UIMONKEY_DRIVES=<folder made by ui_soak_drives.py>: its music is linked, its databases are copied.
    case " ${arms[*]} " in *-soak*)
        [ -n "${UIMONKEY_DRIVES:-}" ] || { python3 "$REPO/tools/az01-packer/ui_soak_drives.py" "$W/demo.db" "$W/made"; UIMONKEY_DRIVES=$W/made; }
        cp -al "$UIMONKEY_DRIVES" "$W/drives"
        find "$W/drives" -type f ! -name '*.mp3' -exec cp --remove-destination {} {}.new \; -exec mv {}.new {} \; ;;
    esac
    for arm in "${arms[@]}"; do
        unshare -m -n -p -f --kill-child bash "$0" "$W" "$BOARD" --inner "$arm"
    done
    # A run keeps what the report and a person read (logs, tables, pictures); the image and the stand-ins go (up to 900 MB a board).
    if [ "${UIMONKEY_KEEP:-0}" != 1 ]; then
        rm -rf "$W/rootfs.ext2" "$W/music" "$W/drives" "$W/made" "$W/enginex-suite" "$W/demo.db" "$W/packs" "$W"/*.so "$W"/*/root
    fi
    if [ -n "${STORM_SOAK:-}" ]; then exec python3 -I "$REPO/tools/az01-packer/browse_soak.py" "$W"; fi
    case " ${arms[*]} " in *-storm*) exec python3 -I "$REPO/tools/az01-packer/browse_storm.py" report "$W" ;; esac
    exec python3 -I "$REPO/tools/az01-packer/ui_monkey_report.py" "$W"
fi

arm=${4:?arm required}
ui=${arm%-*} mode=${arm#*-}
O=$W/$arm
R=$O/root
mkdir -p "$R" "$O/shots"
mount --make-rprivate /
ip link set lo up
mount -o loop,ro "$W/rootfs.ext2" "$R"
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
[ "$KIND" != az04 ] || mount -t tmpfs tmpfs "$R/var"
[ "$KIND" = az04 ] || mount -t tmpfs tmpfs "$R/var/volatile"
mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache" "$R/var/lib/dbus"
if [ "$KIND" = az04 ]; then
    ln -sf volatile/tmp "$R/var/tmp"; ln -sf volatile/log "$R/var/log"; ln -sf ../run "$R/var/run"
    printf '1234567890abcdef1234567890abcdef\n' > "$R/var/lib/dbus/machine-id"
fi
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" "$R/run/dbus" "$R/tmp/home" "$R/tmp/uimk-shots" \
    "$R/data/enginex/ui/packs" "$R/data/music" "$R/data/inMusicTempFiles" "$R/data/AppDataUser/AIR Music Technology/Engine/State"
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
lower=$(echo "$BOARD" | tr A-Z a-z)
printf '%s\0' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
case "$KIND" in
    gen1) compat="inmusic,$lower\0rockchip,rk3288" ;;
    gen2) second=az05; [ "$BOARD" = JC11S ] && second=az01; compat="inmusic,$lower\0inmusic,$second\0rockchip,rk3288" ;;
    az04) compat="inmusic,$lower\0rockchip,rk3588" ;;
esac
printf "$compat\0" > "$R/sys/firmware/devicetree/base/compatible"
# The battery models' Engine reads mains and battery state and powers off ("Poweroff" quit reason, before any page) when the
# files are missing: mains power and a full battery, in the sandbox's own /sys.
case "$BOARD" in
    JP11 | JP11S | NH10)
        supply=$R/sys/class/power_supply
        mkdir -p "$supply/az01-ac-power" "$supply/sbs-3-000b"
        echo Mains > "$supply/az01-ac-power/type"; echo 1 > "$supply/az01-ac-power/online"
        echo Battery > "$supply/sbs-3-000b/type"; echo Full > "$supply/sbs-3-000b/status"
        echo 1 > "$supply/sbs-3-000b/present"; echo 100 > "$supply/sbs-3-000b/capacity" ;;
esac
mount -t proc -o ro proc "$R/proc"
# Engine insists on these interrupt lines; its affinity writes stay in the tmpfs.
irqs='41:ttyS0'
[ "$KIND" != az04 ] || irqs='41:ttyS0 42:dwc3 43:fea10000.dma-controller'
echo '           CPU0' > "$O/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
for spec in $irqs; do
    printf ' %s:        100     GICv2  32 Level     %s\n' "${spec%%:*}" "${spec##*:}" >> "$O/interrupts"
    mkdir -p "$R/proc/irq/${spec%%:*}"
    echo f > "$R/proc/irq/${spec%%:*}/smp_affinity"; echo 0-3 > "$R/proc/irq/${spec%%:*}/smp_affinity_list"
done
mount --bind "$O/interrupts" "$R/proc/interrupts"
mount --bind "$W/demo.db" "$R/usr/Engine/Content/DemoDevice/Engine Library/Database2/m.db"
mount -o remount,bind,ro "$R/usr/Engine/Content/DemoDevice/Engine Library/Database2/m.db"
# Random taps reach every button: whatever would touch the machine is a recording stand-in (as in the release gate).
mkdir -p "$R/run/uimk"
printf '#!/bin/sh\necho "$0 $*" >> /tmp/blocked.log\nexit 0\n' > "$R/run/uimk/blocked"
chmod +x "$R/run/uimk/blocked"
for f in /sbin/reboot /sbin/poweroff /sbin/shutdown /sbin/halt /usr/bin/systemctl /usr/sbin/kexec /usr/sbin/az01-update /usr/bin/timedatectl \
    /usr/Engine/Scripts/encrypt-fs.sh /usr/Engine/Scripts/factory-reset.sh /usr/Engine/Reporter; do
    t=$(chroot "$R" /bin/readlink -f "$f" 2>/dev/null || true)
    [ -n "$t" ] && [ -f "$R$t" ] && [ "${t##*/}" != busybox ] && [ "${t##*/}" != busybox.nosuid ] && mount --bind "$R/run/uimk/blocked" "$R$t"
done
mkdir -p "$R/tmp/lib"
cp "$W/libengine-ui-hook.so" "$W/ctlseq.so" "$W/alsa-null.so" "$W/qtlog.so" "$W/gone.so" "$R/tmp/lib/"
preload=/tmp/lib/qtlog.so:/tmp/lib/gone.so:/tmp/lib/alsa-null.so:/tmp/lib/libengine-ui-hook.so:/tmp/lib/ctlseq.so
# The soak arms count what lives and grows; nothing may be kept back there.
[ "$mode" != soak ] || { cp "$W/soaktrace.so" "$R/tmp/lib/"; preload=/tmp/lib/soaktrace.so:${preload/\/tmp\/lib\/gone.so:/}; }
[ "$KIND" = gen1 ] || { cp "$W/identity.so" "$R/tmp/lib/"; preload=/tmp/lib/identity.so:$preload; }
pack=$R/data/enginex/ui/packs/en
case "$ui" in
    stock)
        # The pack holds only the probe and every hook feature but ui-packs is off, except the three the stand-in sound card needs.
        mkdir -p "$pack"
        sed -n 's/^ *X([A-Z0-9_]*, "\([a-z0-9-]*\)").*/\1/p' "$REPO/tools/ui-mod/hook_features.h" \
            | grep -vx -e ui-packs -e alsa-timestamp -e src-mode -e dsp-guards > "$R/data/enginex/hook-disable.conf" ;;
    enginex) for l in en zh-Hans zh-Hant es; do cp -a "$W/packs/$l" "$R/data/enginex/ui/packs/"; done ;;
    ultra) for l in en zh-Hans zh-Hant es; do cp -a "$W/packs/$l" "$W/packs/$l-ultra" "$R/data/enginex/ui/packs/"; done ;;
esac
[ "$ui" = stock ] || [ ! -d "$W/packs/shared" ] || cp -a "$W/packs/shared" "$R/data/enginex/ui/packs/"
[ "$ui" = stock ] || [ ! -d "$W/packs/icons" ] || cp -a "$W/packs/icons" "$R/data/enginex/ui/"
for p in "$R"/data/enginex/ui/packs/*; do
    [ "${p##*/}" != shared ] || continue
    mkdir -p "$p/Skins/Common/Items"
    sed "s/@BOARD@/$BOARD/g; s/@UI@/$ui/g; s/@MODE@/$mode/g; s/@SEED@/${UIMONKEY_SEED:-1}/g; s/@SECONDS@/${UIMONKEY_SECONDS:-240}/g; s/@BURST@/${UIMONKEY_BURST:-25}/g; s/@PAGES@/${UIMONKEY_PAGES:-}/g; s/@SHOTS@/${UIMONKEY_SHOTS:-0}/g; s/@LOADS@/${UIMONKEY_LOADS:-150}/g" \
        "$REPO/tools/az01-packer/ui-monkey-probe.qml" > "$p/Skins/Common/Items/QmlWarnings.qml"
done
cp "$W/music/"*.wav "$R/data/music/"
printf 'lang=en\n%b' "${UIMONKEY_SETTINGS:-}" > "$R/data/enginex/ui/settings.conf"
[ "$ui" != ultra ] || printf 'performance_mode=ultra\n' >> "$R/data/enginex/ui/settings.conf"
# The guard's boot token, as on a deck: without one the screens ask for it once a second all evening.
[ "$mode" != soak ] || printf 'soak\n' > "$R/data/enginex/ui/boot-token"
chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$O/dbus.log" 2>&1 || true
# USB drives by a stand-in for the deck's drive service, all plugged in at the start; the probe pulls and plugs them.
if [ "$mode" = usb ] || [ "$mode" = wait ] || [ "$mode" = drag ] || [ "$mode" = soak ]; then
    mount -t tmpfs tmpfs "$R/media"
    cp "$W/enginex-suite" "$R/tmp/rb-bridge"
    names=()
    for d in "$W"/drives/*; do
        names+=("${d##*/}")
        [ -d "$d/PIONEER" ] && [ ! -d "$d/Engine Library" ] || continue
        mkdir -p "$R/media/${d##*/}"; mount --bind "$d" "$R/media/${d##*/}"
        chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home /tmp/rb-bridge --mount-path "/media/${d##*/}" >> "$O/rb-bridge.log" 2>&1 || echo "rb-bridge failed on ${d##*/}"
        umount "$R/media/${d##*/}"
    done
    python3 "$REPO/tools/az01-packer/edisksd_fixture.py" "$R" "$W/drives" 18001 "${names[@]}" > "$O/drives.log" 2>&1 &
    fixture=$!
    for _ in $(seq 50); do grep -q ready "$O/drives.log" 2>/dev/null && break; sleep 0.1; done
    grep -q ready "$O/drives.log" || { echo "UIMONKEY FAIL: the drive service did not start: $(tail -n 1 "$O/drives.log")"; exit 1; }
fi
# The panel answers Engine's MIDI Identity Request with its family code and the firmware version the image ships, or Engine quits to
# update the panel. The other boards run without a panel (panel_identity.py knows their answers too; not tried here).
case "$BOARD" in JP21) family=12 ;; JP20) family=11 ;; *) family= ;; esac
if [ -z "${CTLSEQ_IDENTITY:-}" ] && [ -n "$family" ]; then
    version=$(python3 -I -c 'import json,sys; print(" ".join("%02X" % int(x) for x in json.load(open(sys.argv[1]))["version"].split(".")))' \
        "$R/usr/Engine/Firmware/$BOARD Controller/firmware.json")
    export CTLSEQ_IDENTITY="F0 7E 00 06 02 00 02 0B $family 00 00 $version 00 F7"
elif [ -z "${CTLSEQ_IDENTITY:-}" ] && [ "$BOARD" = NH08 ]; then
    export CTLSEQ_IDENTITY="F0 7E 00 06 02 00 01 3F 3F 00 00 01 00 00 31 00 F7"
fi
[ -n "${CTLSEQ_IDENTITY:-}" ] || preload=${preload%:*}
# No clock, reboot, module or raw I/O rights inside: a random tap on Settings must not set the build host's clock.
drop="setpriv --bounding-set=-sys_time,-sys_boot,-sys_module,-sys_rawio,-syslog,-wake_alarm"
suite_args=(--state-dir /tmp/home/state)
if [ "$mode" = storm ]; then . "$REPO/tools/az01-packer/browse-storm-guest.sh"; storm_services; fi
if [ "$ui" != stock ]; then
    cp "$W/enginex-suite" "$R/tmp/enginex-suite"
    # UIMONKEY_PAGES=wait: a stand-in before stream-sync lets the requests that can wait on a deck wait.
    port=8080
    [ "${UIMONKEY_PAGES:-}" != wait ] || { port=18080; python3 -I "$REPO/tools/az01-packer/ui-slow-service.py" 8080 $port "$O/requests.tsv" & slow=$!; }
    $drop chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home /tmp/enginex-suite stream-sync \
        --listen :$port --disable-guard --embed-prolink=false "${suite_args[@]}" > "$O/stream-sync.log" 2>&1 &
    suite=$!
    for _ in $(seq 100); do (exec 3<>/dev/tcp/127.0.0.1/$port) 2>/dev/null && break; sleep 0.2; done
fi
# A stand-in Icecast server for the Live Stream of the air arm, on the sandbox's own loopback.
if [ "$mode" = air ]; then
    python3 -I - "$O/icecast.log" <<'PY' &
import socketserver, sys
log = open(sys.argv[1], "a", buffering=1)
class Source(socketserver.StreamRequestHandler):
    def handle(self):
        request = self.rfile.readline().decode("latin-1").strip()
        while self.rfile.readline() not in (b"\r\n", b"\n", b""):
            pass
        log.write(request + "\n")
        self.wfile.write(b"HTTP/1.0 200 OK\r\n\r\n")
        self.wfile.flush()
        if request.startswith(("PUT ", "SOURCE ")):
            total = 0
            while chunk := self.rfile.read1(65536):
                total += len(chunk)
            log.write("source closed after %d bytes\n" % total)
class Server(socketserver.ThreadingTCPServer):
    daemon_threads = allow_reuse_address = True
Server(("127.0.0.1", 18000), Source).serve_forever()
PY
fi
# The panel as Engine lays it out: every model is 1280 x 800, SYSTEM ONE stands upright.
case "$BOARD" in RMZ2) size='"width":800,"height":1280' ;; *) size='"width":1280,"height":800' ;; esac
printf '{"screens":[{"name":"panel","x":0,"y":0,%s,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n' "$size" > "$R/tmp/lib/screen.json"
# Both PRIME 4 Engines look for "PRIME 4 Audio" (PRIME 4+ too, as dvs-sandbox.sh), with its eight inputs; without it no track loads.
# PRIME GO+'s Engine looks for PRIME GO's card, Mixstream Pro+'s for Mixstream Pro's, the SC6000 players' for SC5000's.
case "$BOARD" in JC11 | JC11S) card="PRIME 4 Audio" ins=8 ;; JP11S) card=JP11 ins=2 ;; NH08S) card=NH08 ins=2 ;; JP13 | JP14) card=JP07 ins=2 ;; *) card=$BOARD ins=2 ;; esac
case "$BOARD" in JP07 | JP08 | JP13 | JP14) outs=4 ;; *) outs=8 ;; esac
if [ "$mode" = storm ]; then storm_run; exit 0; fi
limit=$((420 + ${UIMONKEY_SECONDS:-240}))
[ "$mode" != soak ] || limit=$((limit + 15 * ${UIMONKEY_LOADS:-150}))
[ "$mode" != text ] || limit=1500
start=$SECONDS runs=0
echo -e 'seconds\tkind\tkB' > "$O/memory.tsv"
while :; do
    runs=$((runs + 1))
    $drop chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib LD_PRELOAD="$preload" \
        QT_QPA_PLATFORM=offscreen:configfile=/tmp/lib/screen.json QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 ENGINEX_BOOTVID=0 UIMONKEY_LOG=/tmp/qt-$runs.tsv UIMONKEY_SNAP=/tmp/soak.tsv ${UIMONKEY_POISON:+UIMONKEY_POISON=1} \
        SBX_CARD="${UIMONKEY_CARD:-$card}" SBX_OUT="${UIMONKEY_OUT:-$outs}" SBX_IN=$ins SBX_CLOCK_HZ=48000 CTLSEQ_TRACE=/dev/null CTLSEQ_IDENTITY="${CTLSEQ_IDENTITY:-}" \
        /usr/Engine/Engine -d0 -noSplashScreen > "$O/engine-$runs.log" 2>&1 &
    engine=$!
    rc=0 why=exit
    while kill -0 "$engine" 2>/dev/null; do
        sleep 2
        rss=$(awk '/^VmRSS/{print $2}' "$R/proc/$engine/status" 2>/dev/null || true)
        [ -z "$rss" ] || printf '%s\tengine\t%s\n' "$((SECONDS - start))" "$rss" >> "$O/memory.tsv"
        if grep -aq 'UIMK DONE|' "$R/tmp/qt-$runs.tsv" 2>/dev/null; then why=done; kill -TERM "$engine" 2>/dev/null || true; sleep 2; kill -KILL "$engine" 2>/dev/null || true; break; fi
        if [ $((SECONDS - start)) -gt "$limit" ]; then why=timeout; kill -KILL "$engine" 2>/dev/null || true; break; fi
        if [ -n "$rss" ] && [ "$rss" -gt 3500000 ]; then why=memory; kill -KILL "$engine" 2>/dev/null || true; break; fi
    done
    wait "$engine" || rc=$?
    cp "$R/tmp/engine-quit-reason" "$O/quit-reason-$runs" 2>/dev/null && rm -f "$R/tmp/engine-quit-reason" || : > "$O/quit-reason-$runs"
    printf '%s\t%s\t%s\t%s\n' "$runs" "$why" "$rc" "$(tr '\n' ' ' < "$O/quit-reason-$runs")" >> "$O/runs.tsv"
    # A random tap can end Engine the regular way (Computer mode, Reboot): start it again, with another seed, for the time that is left.
    [ "$why" = exit ] && { [ "$mode" = monkey ] || [ "$mode" = usb ]; } && [ "$runs" -lt 6 ] && [ $((SECONDS - start)) -lt $((limit - 90)) ] || break
    seed=$((${UIMONKEY_SEED:-1} + 1000 * runs))
    [ "$mode" != usb ] || seed=$(($(grep -aoE 'ACT\|usb\|[0-9]+' "$R/tmp/qt-$runs.tsv" | tail -n 1 | grep -oE '[0-9]+$' || echo 0) + 2))
    sed -i "s/Number(\"[0-9]*\") || 1$/Number(\"$seed\") || 1/; s/skipTour: false/skipTour: true/" "$R"/data/enginex/ui/packs/*/Skins/Common/Items/QmlWarnings.qml
    # The hook keeps the pack it read in here; without this Engine would start with the first probe again.
    rm -f "$R"/data/enginex/ui/packs/*/.pack.bin
done
[ -z "${suite:-}" ] || kill "$suite" 2>/dev/null || true
[ -z "${fixture:-}" ] || kill "$fixture" 2>/dev/null || true
[ -z "${slow:-}" ] || kill "$slow" 2>/dev/null || true
cat "$R"/tmp/qt-*.tsv > "$O/qt.tsv" 2>/dev/null || true
cp "$R"/tmp/uimk-shots/*.png "$O/shots/" 2>/dev/null || true
cp "$R/tmp/uimk-crash.txt" "$O/crash.txt" 2>/dev/null || true
cp "$R/tmp/blocked.log" "$R/tmp/soak.tsv" "$O/" 2>/dev/null || true
cp "$R/data/enginex/ui/settings.conf" "$O/settings-after.conf" 2>/dev/null || true
echo "UIMONKEY $BOARD $arm: $(tail -n 1 "$O/runs.tsv" | tr '\t' ' '), $(wc -l < "$O/qt.tsv") messages"
