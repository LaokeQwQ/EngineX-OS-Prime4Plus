#!/bin/bash
# Real-Engine smoke for the deck's "analyze again" Stems prompt (sandbox only, never a real deck).
#   bash tools/az01-packer/stems-reanalyze-sandbox.sh <release-image> [BOARD]
# Runs as root on the aarch64 build host, holds no deck connection. It builds the packs from this checkout, injects a
# sandbox-only Timer into the copy of EmbeddedMain.qml that calls the real generated functions, and starts the
# native armhf Engine from the image in unshare + chroot (the doc-shots.sh worker). Logged lines: SR-SMOKE.
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
IMG=${1:?release image required}
BOARD=${2:-JP07}
mapfile -t LEGACY_INPUTS < <(PYTHONPATH="$REPO/tools/az01-packer" python3 -c \
    'import legacy_names as legacy; print(legacy.DATA_DIR); print(legacy.IMAGE_DIR); print(legacy.LAB)')
W=$(mktemp -d /var/tmp/stems-reanalyze-sandbox.XXXXXX)
trap 'rm -rf "$W"' EXIT
mkdir -p "$W/tls" "$W/mock" "$W/packs" "$W/raw"
python3 -I "$REPO/tools/az01-packer/az01_packer.py" unpack "$IMG" --output "$W/image" > "$W/unpack.json"
python3 -I "$REPO/tools/ui-mod/build_packs.py" --release --qrc "${LEGACY_INPUTS[2]}/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"
(cd "$W/tls" &&
 openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=mock-ca -keyout ca.key -out ca.pem -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign,cRLSign 2>/dev/null &&
 openssl req -newkey rsa:2048 -nodes -subj /CN=github.com -keyout leaf.key -out leaf.csr 2>/dev/null &&
 printf 'subjectAltName=DNS:github.com,DNS:api.github.com\nextendedKeyUsage=serverAuth\n' > leaf.ext &&
 openssl x509 -req -in leaf.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -out leaf.pem -extfile leaf.ext 2>/dev/null)
printf '127.0.0.1 localhost\n127.0.0.1 api.github.com github.com\n' > "$W/hosts"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
printf '{\n\t"device": "/dev/dri/%s",\n\t"headless": "1280x800",\n\t"hwcursor": false\n}\n' "${DOC_SHOT_DRM_CARD:-card0}" > "$W/ScreenConfiguration.json"
# Sandbox-only injection: the real functions, driven once the UI is up.
python3 -I - "$W/packs/en/Skins/Embedded/EmbeddedMain.qml" "$REPO/tools/az01-packer/stems-reanalyze-smoke.qml.inc" <<'PY'
import sys
path, inc = sys.argv[1:]
s = open(path, encoding="utf-8").read()
anchor = "\tfunction scReNotice(text) {"
assert s.count(anchor) == 1
open(path, "w", encoding="utf-8").write(s.replace(anchor, open(inc, encoding="utf-8").read() + anchor))
PY
cp "$REPO/tools/az01-packer/stems-reanalyze-probe.qml" "$W/probe.qml"
IMG_EXT2=$W/image/rootfs.ext2
DOC_SHOT_BOARD=$BOARD DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-60} unshare -m -n -p -f --kill-child \
    bash "$REPO/tools/az01-packer/doc-shots.sh" --render-one "$W" "$IMG_EXT2" en en v0 "$W/raw/en.png" || true
grep -a 'SR-SMOKE' "$W/engine-en.log" || true
grep -a -i 'qml.*error\|parse error' "$W/engine-en.log" | head -5 || true
grep -aq 'SR-SMOKE DONE' "$W/engine-en.log" && echo "PASS: smoke ran" || { echo "FAIL: smoke did not finish"; exit 1; }
[ -z "${SR_SMOKE_KEEP:-}" ] || { mkdir -p "$SR_SMOKE_KEEP"; cp "$W/engine-en.log" "$W/raw/en.png" "$SR_SMOKE_KEEP"/ 2>/dev/null || true; }
