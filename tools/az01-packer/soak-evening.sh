#!/bin/bash
# Sandbox only, ARM build host as root: does it get slower the longer it plays (#499)? The same evening in fast motion with the
# screens, hook and services of each build, side by side on one host, on the board's real 5.4.0 Engine.
#   soak-evening.sh prep <work> "<board> ..." <label>=<commit> [...]   builds each commit once; run again to add a build
#   soak-evening.sh run <work> "<label> ..." <board>:<deck|browse> [...]
#   soak-evening.sh report <work> "<label> ..."                        the first label is the one the others are compared with
# deck: SOAK_LOADS (120) loads from an Engine drive and a rekordbox stick onto two playing decks (ui-monkey.sh, -soak).
# browse: SOAK_ROUNDS (40) rounds in the browser, playlists, folders, search, files, history, a stick and a streaming service
# (browse-storm.sh with STORM_SOAK). At most SOAK_PARALLEL (2) sandboxes at once, each in an enginex-run slot.
# The harness is this checkout's for every build; only the product (screens, hook, enginex-suite) is the build's own.
# <work>/runs/<label>-<board>-<test>/ holds a run, .log beside it what it said, .services.tsv what soak_sample.py saw.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$here/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
LAB=${ENGINEX_LAB:-$legacy_lab}
verb=${1:?prep, run or report}
W=$(realpath -m "${2:?work folder required}")

image_of() {
    case "$1" in
        JP07) echo gen1 SC5000 ;;
        JC11) echo gen1 PRIME4 ;;
        JP21) echo gen2 SCLIVE4 ;;
        *) echo "soak-evening: no image for board $1 here" >&2; return 1 ;;
    esac
}

rootfs() { # <board>: once per work folder
    local out=$W/rootfs/$1.ext2 kind name
    [ ! -f "$out" ] || return 0
    read -r kind name < <(image_of "$1")
    mkdir -p "$W/rootfs"
    if [ "$kind" = gen1 ]; then
        python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$LAB/fw-5.4.0/$name-5.4.0-Update.img" --output "$W/rootfs/$1.unpacked" > "$W/rootfs/$1.log"
        mv "$W/rootfs/$1.unpacked/rootfs.ext2" "$out"
        rm -rf "$W/rootfs/$1.unpacked"
    else
        python3 - "$REPO" "$LAB/fw-5.4.0/$name-5.4.0-Update.img" "$out" <<'PY'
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
}

product() { # <label> <commit>: screens, hook and services as that commit builds them
    local src=$W/src/$1 out=$W/build/$1
    [ ! -f "$out/ready" ] || return 0
    [ -d "$src" ] || git -C "$REPO" worktree add -q --detach "$src" "$2"
    mkdir -p "$out"
    python3 "$src/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$out/packs" > "$out/packs.log"
    (cd "$src/tools/ui-mod" && OUT="$out/libengine-ui-hook.so" sh build.sh)
    (cd "$src" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$out/enginex-suite" ./cmd/enginex-suite)
    git -C "$src" rev-parse HEAD > "$out/ready"
}

drives() { # <board>: the drives of both evenings, the same for every build
    local board=$1
    if [ ! -d "$W/drives-deck" ]; then
        debugfs -R "dump \"/usr/Engine/Content/DemoDevice/Engine Library/Database2/m.db\" $W/demo.db" "$W/rootfs/$board.ext2" 2> /dev/null
        rm -rf "$W/drives-deck.part"
        python3 "$REPO/tools/az01-packer/ui_soak_drives.py" "$W/demo.db" "$W/drives-deck.part"
        mv "$W/drives-deck.part" "$W/drives-deck"
    fi
    if [ ! -f "$W/drives-browse/ready" ]; then # storm_build of browse-storm-guest.sh, with its drives for an evening
        (
            export STORM_SOAK=1 STORM_DRIVES=$W/drives-browse
            prep=$W/prep-browse
            rm -rf "$prep"; mkdir -p "$prep"
            ln -s "$W/rootfs/$board.ext2" "$prep/rootfs.ext2"
            storm_here=$here
            . "$here/browse-storm-guest.sh"
            W=$prep cc=arm-linux-gnueabihf-gcc flags="-O2 -Wall -Wextra -Werror -shared -fPIC" storm_build
            rm -rf "$prep"
        )
    fi
}

one() { # <label> <board> <test>
    local d=$W/runs/$1-$2-$3 b=$W/build/$1 pid rc=0
    [ ! -e "$d" ] || { echo "soak-evening: $d is there already" >&2; return 1; }
    mkdir -p "$W/runs"
    local env=(UIMONKEY_ROOTFS="$W/rootfs/$2.ext2" UIMONKEY_PACKS="$b/packs" UIMONKEY_SUITE="$b/enginex-suite" UIMONKEY_HOOK="$b/libengine-ui-hook.so")
    if [ "$3" = deck ]; then
        # UIMONKEY_SECONDS only widens ui-monkey.sh's time limit here: the evening ends with its last load.
        env "${env[@]}" UIMONKEY_DRIVES="$W/drives-deck" UIMONKEY_LOADS="${SOAK_LOADS:-120}" UIMONKEY_SECONDS=1800 \
            enginex-run sandbox -- bash "$here/ui-monkey.sh" "$d" "$2" enginex-soak > "$d.log" 2>&1 &
    else
        cp -a --sparse=always "$W/drives-browse" "$d.drives" # Engine writes to them
        env "${env[@]}" STORM_SOAK="${SOAK_ROUNDS:-40}" STORM_SOAK_ALL=1 STORM_DRIVES="$d.drives" \
            enginex-run sandbox -- bash "$here/browse-storm.sh" "$d" "$2" 3600 > "$d.log" 2>&1 &
    fi
    pid=$!
    python3 -I "$here/soak_sample.py" "$pid" "$d.services.tsv" &
    local sampler=$!
    local began=$SECONDS
    wait "$pid" || rc=$?
    wait "$sampler" || true
    rm -rf "$d.drives"
    echo "$(date -u +%H:%M:%SZ) $1 $2 $3: exit $rc after $((SECONDS - began)) s" | tee -a "$W/runs/done.txt"
}

case "$verb" in
    prep)
        boards=${3:?boards required}
        mkdir -p "$W"
        for spec in "${@:4}"; do product "${spec%%=*}" "${spec#*=}" & done
        for job in $(jobs -p); do wait "$job"; done
        for board in $boards; do rootfs "$board" & done
        for job in $(jobs -p); do wait "$job"; done
        drives "${boards%% *}"
        echo "soak-evening: ready: $(ls "$W/build" | tr '\n' ' ')"
        ;;
    run)
        labels=${3:?labels required}
        for item in "${@:4}"; do # the builds of one evening start together, so that they share the host's good and bad minutes
            for label in $labels; do
                while [ "$(jobs -rp | wc -l)" -ge "${SOAK_PARALLEL:-2}" ]; do wait -n || true; done
                one "$label" "${item%%:*}" "${item#*:}" &
            done
            wait
        done
        ;;
    report)
        exec python3 -I "$here/soak_compare.py" "$W/runs" ${3:?labels required}
        ;;
    *) echo "soak-evening: unknown verb $verb" >&2; exit 2 ;;
esac
