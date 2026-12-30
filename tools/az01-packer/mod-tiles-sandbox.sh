#!/bin/bash
# Sandbox only, ARM build host as root: the Control Center tiles of Mods (#534) on a board's real 5.4.0 Engine. Six Mods are on: a good
# tile (pkg/mods/testdata/example-tile), one wider than the screen, one that throws, one of an unknown type, one that is no item and one
# that takes long. mod-tiles-probe.qml opens the Control Center, taps, updates a Mod, switches one off and removes one while the page is open.
#   enginex-run sandbox -- bash tools/az01-packer/mod-tiles-sandbox.sh <new-private-dir> <board: JP07 JC11 JP21 RMZ2 JP24>
# Pictures and the Engine log are in <new-private-dir>; exit 1 when a check fails.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
BOARD=${2:?board required}
[ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
LAB=${ENGINEX_LAB:-$(PYTHONPATH="$REPO/tools/az01-packer" python3 -c 'import legacy_names; print(legacy_names.LAB)')}
goarch=arm
case $BOARD in
    JP07) image=$(echo "$LAB"/release-*/SC5000-*-JP07*-Update.img) ;;
    JC11) image=$(echo "$LAB"/release-*/PRIME4-*-JC11*-Update.img) ;;
    JP21) image=$LAB/fw-5.4.0/SCLIVE4-5.4.0-Update.img ;;
    RMZ2) image=$LAB/fw-5.4.0-gen2/SYSTEMONE-5.4.0-Update.img goarch=arm64; export DOC_SHOT_SCREEN_WIDTH=800 DOC_SHOT_SCREEN_HEIGHT=1280 ;;
    JP24) image=$LAB/fw-5.4.0-gen2/PRIME4G2-5.4.0-Update.img goarch=arm64 ;;
    *) echo "unknown board $BOARD" >&2; exit 2 ;;
esac
image=${image##* }
mkdir -p "$W/mods"
cp -r "$REPO/pkg/mods/testdata/example-tile" "$W/mods/"
tile() { # id, entry fields, QML
    mkdir -p "$W/mods/$1"
    printf '{"id":"%s","name":"%s","version":"1.0.0","qmlFiles":{"Tile.qml":"EngineXMods/%s/Tile.qml"},"controlCenterTiles":[{"file":"Tile.qml"%s}]}\n' "$1" "$1" "$1" "$2" > "$W/mods/$1/mod.json"
    printf 'import QtQuick\n%s\n' "$3" > "$W/mods/$1/Tile.qml"
}
tile wide-tile ',"order":30,"wide":true' 'Rectangle { width: 5000; height: 900; color: "#7a1f3d"; Text { anchors.centerIn: parent; color: "white"; font.pixelSize: 28; text: "Middle of its place" } }'
tile throwing-tile ',"order":40' 'Text { property int no: nobody.home; color: "white"; font.pixelSize: 28; text: "It throws"; Component.onCompleted: { throw new Error("tile throws") } }'
tile unknown-type ',"order":1' 'Item { NoSuchType {} }'
tile not-an-item ',"order":2' 'QtObject { property int a: 1 }'
tile slow-tile ',"order":45' 'Text { color: "white"; font.pixelSize: 28; text: "Slow one"; Component.onCompleted: { const end = Date.now() + 1200; while (Date.now() < end); } }'
printf '{"mods":{%s}}\n' "$(for m in "$W"/mods/*/; do printf '"%s":{"enabled":true},' "$(basename "$m")"; done | sed 's/,$//')" > "$W/mods/mods-state.json"
# Version 1.0.1 of the good one, for the update while the page is open.
cp -r "$W/mods/example-tile" "$W/update"
sed -i 's/"version": "1.0.0"/"version": "1.0.1"/' "$W/update/mod.json"
sed -i 's/"Example"/"Example, new"/' "$W/update/Tile.qml"
update=$(tar -C "$W" -cz update | base64 -w0)
sed "s|@UPDATE@|$update|" "$REPO/tools/az01-packer/mod-tiles-probe.qml" > "$W/probe.qml"
(cd "$REPO" && GOOS=linux GOARCH=$goarch GOARM=7 CGO_ENABLED=0 go build -o "$W/suite" ./cmd/enginex-suite)
if [ "$goarch" = arm64 ]; then
    (cd "$REPO/tools/ui-mod" && CROSS= OUT="$W/hook-az04.so" sh build.sh)
    export DOC_SHOT_AZ04_HOOK=$W/hook-az04.so
fi
export DOC_SHOT_BOARD=$BOARD DOC_SHOT_SUITE=$W/suite DOC_SHOT_MODS=$W/mods DOC_SHOT_PAGE_SHOTS=1 DOC_SHOT_CUSTOM_PROBE=$W/probe.qml \
    DOC_SHOT_CUSTOM_OUT=$W/last.png DOC_SHOT_RAW_DIR=$W DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-240}
rc=0
bash "$REPO/tools/az01-packer/doc-shots.sh" "$image" v9.9.9 "$W/out" > "$W/doc-shots.log" 2>&1 || rc=$?
log=$W/engine-en.log
[ -s "$log" ] || { tail -n 20 "$W/doc-shots.log" >&2; exit 1; }
grep -a 'MODTILES ' "$log" | sed 's/^.*MODTILES /MODTILES /; s/ *\[20[0-9T:.Z-]*\].*//' || true
if grep -aE 'ControlCenterTab\.qml.*(Binding loop|TypeError|ReferenceError)' "$log"; then rc=1; fi
if [ "$rc" != 0 ] || ! grep -aEq 'MODTILES DONE passes=[1-9][0-9]* fails=0' "$log"; then echo "$BOARD: FAIL"; exit 1; fi
echo "$BOARD: PASS"
