#!/bin/bash
# The storm integrate.sh lets loose when the browser screens or the hooks change (#499): three minutes on a player and three on a console,
# always the same seed, freed memory poisoned (tools/az01-packer/browse-storm.sh). ARM build host, root.
#   bash tools/dev/browse-storm-short.sh <new work directory> [seconds] [board ...]
# Everything is built once and side by side before the first sandbox slot is taken; the boards then take one slot after the other.
set -euo pipefail
cd "$(dirname "$0")/../.."
W=$(realpath -m "${1:?new work directory required}") seconds=${2:-180}
boards=("${@:3}"); [ ${#boards[@]} -gt 0 ] || boards=(JP07 JP21)
[ ! -e "$W" ] || { echo "refusing existing $W" >&2; exit 2; }
[ ! -f /etc/profile.d/buildtools.sh ] || . /etc/profile.d/buildtools.sh
export ENGINEX_MIGRATION=${ENGINEX_MIGRATION:-$PWD/rootfs-overlay/usr/libexec/enginex-migration}
. "$ENGINEX_MIGRATION"
mkdir -p "$W"
trap 'rm -rf "$W/packs" "$W/packs.tar.gz" "$W/drives" "$W/suite" "$W/hook.so"' EXIT
jobs=()
python3 tools/ui-mod/build_packs.py --qrc "${ENGINEX_LAB:-$legacy_lab}/5.4.0/qrc" --out "$W/packs" > "$W/packs.log" 2>&1 & jobs+=($!)
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$W/suite" ./cmd/enginex-suite > "$W/suite.log" 2>&1 & jobs+=($!)
(cd tools/ui-mod && OUT="$W/hook.so" sh build.sh) > "$W/hook.log" 2>&1 & jobs+=($!)
for j in "${jobs[@]}"; do wait "$j" || { tail -n 20 "$W"/*.log; exit 1; }; done
export UIMONKEY_PACKS=$W/packs UIMONKEY_SUITE=$W/suite UIMONKEY_HOOK=$W/hook.so STORM_DRIVES=$W/drives
rc=0
for board in "${boards[@]}"; do
    enginex-run sandbox -- bash tools/az01-packer/browse-storm.sh "$W/$board" "$board" "$seconds" 1 || rc=1
done
exit $rc
