#!/bin/bash
# Build a <firmware-lab> for the local build-host container from official Engine OS downloads, so the
# tests and sandboxes that read ENGINEX_LAB run without the maintainer's machine. Run in the container:
#   sh tools/buildhost/run.sh 'bash tools/buildhost/fetch-lab.sh'
# Every image is checked against tools/buildhost/firmware.sha256 before anything is extracted from it.
# Layout (what the tests read):
#   fw-5.4.0/<PREFIX>-5.4.0-Update.img       Gen-1 (and SC LIVE 2/4) Engine OS 5.4.0 stock images
#   fw-5.4.0-gen2/<PREFIX>-5.4.0-Update.img  Gen-2 Engine OS 5.4.0 stock images (signed AZ0x containers)
#   fw-5.3.0/<PREFIX>-5.3.0-Update.img       Legacy 5.3.0 Gen-1 (and SC LIVE 2/4) stock images
#   fw-5.3.0-gen2/<PREFIX>-5.3.0-Update.img  Legacy 5.3.0 Gen-2 stock images
#   fw/SC5000-5.0.4-Update.img               the 5.0.4 base
#   5.4.0/qrc, 5.3.0/qrc, 5.0.4/qrc          Engine's QML resources (tools/ui-mod/extract_qrc.py)
#   5.4.0/tree, 5.3.0/tree, 5.0.4/tree       the SC5000 root file systems (usr/Engine/Engine ...)
#   <gen2 rootfs dir>/rootfs                 SC LIVE 4 5.4.0 root file system (GATE_GEN2_ROOTFS)
#   <az04 rootfs dir>/rootfs                 SYSTEM ONE 5.4.0 root file system (GATE_AZ04_ROOTFS)
#   sbin/fsck.hfsplus                        static ARMv7 fsck.hfsplus (kernel-modules/build_modules.sh tools)
set -euo pipefail
cd "$(dirname "$0")/../.."
REPO=$PWD
LAB=${ENGINEX_LAB:-/work/lab}
SUMS=$REPO/tools/buildhost/firmware.sha256
CDN540=https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63
CDN530=https://public.inmusiccdn.com/Engine/5.3.0/RELEASE/d41cd81e67f225bf
CDN504=https://public.inmusiccdn.com/Engine/5.0.4/RELEASE/48fd65b16041710b
# The directory names the tests use for the Gen-2 and AZ04 root file systems.
GEN2_DIR=$(sed -n 's/.*GATE_GEN2_ROOTFS:-\$ENGINEX_LAB\/\([^/}]*\)\/rootfs.*/\1/p' tools/az01-packer/release-gate.sh)
AZ04_DIR=$(sed -n 's/.*GATE_AZ04_ROOTFS:-\$ENGINEX_LAB\/\([^/}]*\)\/rootfs.*/\1/p' tools/az01-packer/release-gate.sh)
[ -n "$GEN2_DIR" ] && [ -n "$AZ04_DIR" ] || { echo "cannot read the lab rootfs directories from release-gate.sh" >&2; exit 2; }
GEN1="SC5000 SC5000M PRIMEGO SC6000 SC6000M PRIME4 PRIME2 MIXSTREAMPRO"
GEN2="SCLIVE4 SCLIVE2 PRIME4PLUS PRIMEGOPLUS MIXSTREAMPROPLUS MIXSTREAMPROGO PRIME4G2 SYSTEMONE"
step() { printf '\n== %s\n' "$*"; }

fetch() { # <url> <lab-relative path>: download once, then always check against firmware.sha256
    local dest=$LAB/$2 want
    want=$(awk -v n="$2" '$2==n{print $1}' "$SUMS")
    [ -n "$want" ] || { echo "no pinned SHA-256 for $2 in $SUMS" >&2; exit 2; }
    mkdir -p "$(dirname "$dest")"
    if ! { [ -s "$dest" ] && echo "$want  $dest" | sha256sum -c --quiet - 2>/dev/null; }; then
        # Identical images under another model name are copied instead of downloaded again.
        local same; same=$(awk -v h="$want" -v n="$2" '$1==h && $2!=n{print $2}' "$SUMS" | while read -r p; do [ -s "$LAB/$p" ] && echo "$p" && break; done)
        if [ -n "$same" ]; then cp --reflink=auto "$LAB/$same" "$dest.part"; else curl -fsSL --retry 3 -o "$dest.part" "$1"; fi
        echo "$want  $dest.part" | sha256sum -c --quiet - || { rm -f "$dest.part"; echo "SHA-256 mismatch: $1" >&2; exit 1; }
        mv "$dest.part" "$dest"
    fi
    echo "ok $2"
}
rootfs_of() { # <image> <out rootfs.ext2>: AZ01 (Gen-1) or signed AZ0x (Gen-2) container
    python3 - "$REPO" "$1" "$2" <<'PY'
import gzip, importlib.util, json, lzma, subprocess, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
b = image.read_bytes()
if b[:4] == b'AZ01':
    tmp = out.with_suffix('.unpack')
    subprocess.run([sys.executable, '-I', str(repo/'tools/az01-packer/az01_packer.py'), 'unpack', str(image), '--output', str(tmp)],
                   check=True, stdout=subprocess.DEVNULL)
    (tmp/'rootfs.ext2').rename(out); subprocess.run(['rm', '-rf', str(tmp)], check=True)
else:
    spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
    az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
    r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
    payload = b[r['offset']:r['offset'] + r['size']]
    out.write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
}
tree_of() { # <image> <lab-relative dir>: the image's root file system as a directory tree, read-only source
    local dir=$LAB/$2
    [ -x "$dir/usr/Engine/Engine" ] && { echo "ok $2"; return; }
    (
        fs=$(mktemp -p "${TMPDIR:-/tmp}" rootfs.XXXXXX.ext2)
        mnt=$(mktemp -d)
        cleanup() {
            umount "$mnt" 2>/dev/null || :
            rmdir "$mnt" 2>/dev/null || :
            rm -f "$fs"
        }
        trap cleanup EXIT
        rootfs_of "$1" "$fs"
        mount -o loop,ro "$fs" "$mnt"
        rm -rf "$dir.part"; mkdir -p "$dir.part"; cp -a "$mnt/." "$dir.part/"
    )
    rm -rf "$dir"; mv "$dir.part" "$dir"
    echo "ok $2"
}
qrc_of() { # <image> <lab-relative dir>: Engine's QML resources, as build-release.sh extracts them
    local dir=$LAB/$2
    [ -d "$dir/Skins" ] && { echo "ok $2"; return; }
    (
        so="${TMPDIR:-/tmp}/qrc_dump.so"
        trap 'rm -f "$so"' EXIT
        arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$so" tools/ui-mod/qrc_dump.c -ldl
        rm -rf "$dir.part"; mkdir -p "$(dirname "$dir")"
        python3 -I tools/ui-mod/extract_qrc.py --image "$1" --preload "$so" --out "$dir.part" >/dev/null
    )
    rm -rf "$dir"; mv "$dir.part" "$dir"
    echo "ok $2"
}

step "official 5.4.0 images"
for m in $GEN1; do fetch "$CDN540/$m-5.4.0-Update.img" "fw-5.4.0/$m-5.4.0-Update.img"; done
for m in $GEN2; do fetch "$CDN540/$m-5.4.0-Update.img" "fw-5.4.0-gen2/$m-5.4.0-Update.img"; done
for m in SCLIVE4 SCLIVE2; do fetch "$CDN540/$m-5.4.0-Update.img" "fw-5.4.0/$m-5.4.0-Update.img"; done

step "legacy 5.3.0 & 5.0.4 fixture images"
for m in $GEN1; do fetch "$CDN530/$m-5.3.0-Update.img" "fw-5.3.0/$m-5.3.0-Update.img"; done
for m in $GEN2; do fetch "$CDN530/$m-5.3.0-Update.img" "fw-5.3.0-gen2/$m-5.3.0-Update.img"; done
for m in SCLIVE4 SCLIVE2; do fetch "$CDN530/$m-5.3.0-Update.img" "fw-5.3.0/$m-5.3.0-Update.img"; done
fetch "$CDN504/SC5000-5.0.4-Update.img" "fw/SC5000-5.0.4-Update.img"

step "root file systems"
tree_of "$LAB/fw-5.4.0/SC5000-5.4.0-Update.img" 5.4.0/tree
tree_of "$LAB/fw-5.3.0/SC5000-5.3.0-Update.img" 5.3.0/tree
tree_of "$LAB/fw/SC5000-5.0.4-Update.img" 5.0.4/tree
tree_of "$LAB/fw-5.4.0-gen2/SCLIVE4-5.4.0-Update.img" "$GEN2_DIR/rootfs"
tree_of "$LAB/fw-5.4.0-gen2/SYSTEMONE-5.4.0-Update.img" "$AZ04_DIR/rootfs"

step "QML resources"
qrc_of "$LAB/fw-5.4.0/SC5000-5.4.0-Update.img" 5.4.0/qrc
qrc_of "$LAB/fw-5.3.0/SC5000-5.3.0-Update.img" 5.3.0/qrc
qrc_of "$LAB/fw/SC5000-5.0.4-Update.img" 5.0.4/qrc

step "fsck.hfsplus"
if [ ! -x "$LAB/sbin/fsck.hfsplus" ]; then
    mkdir -p "${TMPDIR:-/tmp}/nokernel"
    KERNEL_SRC=${TMPDIR:-/tmp}/nokernel BUILD_ROOT=$LAB/.fsck-build OUTPUT_ROOT=$LAB/.fsck-out bash kernel-modules/build_modules.sh fetch >/dev/null
    BUILD_ROOT=$LAB/.fsck-build OUTPUT_ROOT=$LAB/.fsck-out bash kernel-modules/build_modules.sh tools >/dev/null
    install -D -m 0755 "$LAB/.fsck-out/sbin/fsck.hfsplus" "$LAB/sbin/fsck.hfsplus"; rm -rf "$LAB/.fsck-build" "$LAB/.fsck-out"
fi
echo "ok sbin/fsck.hfsplus"
echo; echo "lab ready: export ENGINEX_LAB=$LAB"
