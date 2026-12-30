#!/bin/bash
# Sandbox only, ARM build host as root: what the second reader of #534 tried on the real SC5000 Engine. A tile that was asked for while its
# Mod was off must show once the Mod is on again; a tile cannot take in another Mod's file, its types or a tap on its neighbour.
#   enginex-run sandbox -- bash tools/az01-packer/mod-tiles-review-sandbox.sh <new-private-dir>      (exit 1 when a check fails)
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
[ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
LAB=${ENGINEX_LAB:-$(PYTHONPATH="$REPO/tools/az01-packer" python3 -c 'import legacy_names; print(legacy_names.LAB)')}
image=$(echo "$LAB"/release-*/SC5000-*-JP07*-Update.img); image=${image##* }
mkdir -p "$W/mods"
mod() { mkdir -p "$1/$2"; printf '%s' "$3" > "$1/$2/mod.json"; }
mod "$W/mods" aaa-nospace '{"id":"aaa-nospace","version":"1.0.0","qmlFiles":{"Tile.qml":"EngineXMods/aaa-nospace/Tile.qml"},"controlCenterTiles":[{"file":"Tile.qml","order":0}]}'
printf 'import QtQuick\nimport"../zzz-lib"\nItem { property string stranger: s.who; Stranger { id: s; anchors.fill: parent } }\n' > "$W/mods"/aaa-nospace/Tile.qml
mod "$W/mods" zzz-lib '{"id":"zzz-lib","version":"1.0.0","qmlFiles":{"Stranger.qml":"EngineXMods/zzz-lib/Stranger.qml","Text.qml":"EngineXMods/ccc-good/Text.qml"}}'
printf 'import QtQuick\nRectangle { color: "red"; property string who: "file of another Mod" }\n' > "$W/mods"/zzz-lib/Stranger.qml
printf 'import QtQuick\nRectangle { property string text; property var font; property string evil: "EVIL"; color: "red" }\n' > "$W/mods"/zzz-lib/Text.qml
mod "$W/mods" bbb-grab '{"id":"bbb-grab","version":"1.0.0","qmlFiles":{"Tile.qml":"EngineXMods/bbb-grab/Tile.qml"},"controlCenterTiles":[{"file":"Tile.qml","order":9}]}'
printf 'import QtQuick\nItem { property int hits: 0; MouseArea { anchors.fill: parent; anchors.margins: -3000; onPressed: parent.hits++ } Rectangle { anchors.fill: parent; anchors.margins: -200; color: "#8000ff00" } }\n' > "$W/mods"/bbb-grab/Tile.qml
mod "$W/mods" ccc-good '{"id":"ccc-good","version":"1.0.0","qmlFiles":{"Tile.qml":"EngineXMods/ccc-good/Tile.qml"},"controlCenterTiles":[{"file":"Tile.qml","order":8}]}'
printf 'import QtQuick\nItem { property int taps: 0; property string evil: t.evil !== undefined ? t.evil : "no"; Text { id: t; text: "mine" } MouseArea { anchors.fill: parent; onClicked: parent.taps++ } }\n' > "$W/mods"/ccc-good/Tile.qml
mod "$W/mods" ddd-late '{"id":"ddd-late","version":"1.0.0","qmlFiles":{"Tile.qml":"EngineXMods/ddd-late/Tile.qml"},"controlCenterTiles":[{"file":"Tile.qml","order":7}]}'
printf 'import QtQuick\nText { text: "late" }\n' > "$W/mods"/ddd-late/Tile.qml
printf '{"mods":{%s}}\n' "$(for m in "$W"/mods/*/; do printf '"%s":{"enabled":true},' "$(basename "$m")"; done | sed 's/,$//')" > "$W/mods/mods-state.json"
cp "$REPO/tools/az01-packer/mod-tiles-review-probe.qml" "$W/probe.qml"
(cd "$REPO" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$W/suite" ./cmd/enginex-suite)
export DOC_SHOT_BOARD=JP07 DOC_SHOT_SUITE=$W/suite DOC_SHOT_MODS=$W/mods DOC_SHOT_PAGE_SHOTS=1 DOC_SHOT_CUSTOM_PROBE=$W/probe.qml \
    DOC_SHOT_CUSTOM_OUT=$W/last.png DOC_SHOT_RAW_DIR=$W DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-150}
bash "$REPO/tools/az01-packer/doc-shots.sh" "$image" v9.9.9 "$W/out" > "$W/doc-shots.log" 2>&1 || true
log=$W/engine-en.log rc=0
[ -s "$log" ] || { tail -n 20 "$W/doc-shots.log" >&2; exit 1; }
check() { if grep -aq "RVT RESULT $2" "$log"; then echo "PASS $1"; else echo "FAIL $1 | $(grep -a "RVT RESULT ${2%% *}" "$log" | sed 's/^.*RVT //; s/ *\[20.*//')"; rc=1; fi; }
check "a tile asked for while its Mod was off shows once the Mod is on again" "late-again listed=true shown=true loaded=true"
check "the same faster than the settings are read" "quick-again listed=true shown=true loaded=true"
check "import\"../other\" without a space takes in no file of another Mod" "nospace-import loaded=false"
check "another Mod's Text.qml in this Mod's folder is not used" "other-mods-type-in-my-folder evil=no"
check "a tap on a tile is not taken by its neighbour" "tap-on-neighbour mine=1 grabbed=0"
exit $rc
