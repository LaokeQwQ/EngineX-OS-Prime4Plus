#!/bin/sh
# Dedicated Denon DJ PRIME 4+ (inmusic,jc11s / PRIME4PLUS) release & CI builder.
# Builds ONLY PRIME 4+ Gen-2 armhf artifacts from official PRIME4PLUS-5.4.0-Update.img.
#
# Usage:
#   sh tools/az01-packer/build-prime4plus.sh [options]
#
# Options:
#   --version <V>         EngineX version (default: rootfs-overlay/etc/enginex/version.txt)
#   --release-tag <TAG>   v<V> or v<V>-rN, 1-99 (image and installers get -rNN; default: v<V>)
#   --fw-img <path>       Official PRIME4PLUS-5.4.0-Update.img (else downloaded & verified)
#   --qrc-dir <dir>       Extracted 5.4.0 QRC directory (else extracted via qemu-arm + qrc_dump.so)
#   --history <path>      Optional page-history.tar.xz for older Mods (default: PAGE_HISTORY)
#   --out <dir>           Output directory (must not exist; default: ./out/prime4plus-<V>)
#   --skip-installers     Skip building the 4 EngineX-Installer-<V>[-rNN]-* host archives
#   --apfs-fuse <path>    Static ARMv7 apfs-fuse binary to bundle into bundle/bin/apfs-fuse
#   --lklfuse <path>      Static-libfuse ARMv7 lklfuse binary to bundle into bundle/bin/lklfuse
#   --build-fs-helpers    Build missing armhf lklfuse and apfs-fuse helpers from pinned sources
#   --fsck-hfsplus <path> Static ARMv7 fsck.hfsplus (else built from pinned hfsprogs sources)
#   --aacenc <path>       ARMv7 enginex-aacenc binary (else built via tools/aacenc/build.sh if headers available)
#   --require-aacenc      Fail instead of warning if enginex-aacenc cannot be built
#   -h, --help            Show this help
set -eu

OFFICIAL_FW_URL="https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63/PRIME4PLUS-5.4.0-Update.img"
OFFICIAL_FW_SHA256="d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d"
MODEL_PREFIX="PRIME4PLUS"
MODEL_SLUG="Denon-PRIME-4-Plus-JC11S"

SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)

usage() {
    sed -n '2,/^#   -h,/p' "$0" | sed 's/^# \{0,1\}//'
}

die() {
    printf 'build-prime4plus: %s\n' "$*" >&2
    exit 2
}

log() {
    printf '==> %s\n' "$*"
}

VERSION=""
RELEASE_TAG_OPT=""
FW_IMG=""
QRC_DIR=""
PAGE_HISTORY=${PAGE_HISTORY:-}
OUT=""
SKIP_INSTALLERS=0
APFS_FUSE=""
LKLFUSE=""
BUILD_FS_HELPERS=0
FSCK_HFSPLUS=""
AACENC=""
REQUIRE_AACENC=0

while [ "$#" -gt 0 ]; do
    case "$1" in
        --version) [ "$#" -ge 2 ] || die "--version requires a value"; VERSION=$2; shift 2 ;;
        --release-tag) [ "$#" -ge 2 ] || die "--release-tag requires a value"; RELEASE_TAG_OPT=$2; shift 2 ;;
        --fw-img) [ "$#" -ge 2 ] || die "--fw-img requires a path"; FW_IMG=$2; shift 2 ;;
        --qrc-dir) [ "$#" -ge 2 ] || die "--qrc-dir requires a path"; QRC_DIR=$2; shift 2 ;;
        --history) [ "$#" -ge 2 ] || die "--history requires a path"; PAGE_HISTORY=$2; shift 2 ;;
        --out) [ "$#" -ge 2 ] || die "--out requires a path"; OUT=$2; shift 2 ;;
        --skip-installers) SKIP_INSTALLERS=1; shift ;;
        --apfs-fuse) [ "$#" -ge 2 ] || die "--apfs-fuse requires a path"; APFS_FUSE=$2; shift 2 ;;
        --lklfuse) [ "$#" -ge 2 ] || die "--lklfuse requires a path"; LKLFUSE=$2; shift 2 ;;
        --build-fs-helpers) BUILD_FS_HELPERS=1; shift ;;
        --fsck-hfsplus) [ "$#" -ge 2 ] || die "--fsck-hfsplus requires a path"; FSCK_HFSPLUS=$2; shift 2 ;;
        --aacenc) [ "$#" -ge 2 ] || die "--aacenc requires a path"; AACENC=$2; shift 2 ;;
        --require-aacenc) REQUIRE_AACENC=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) die "unknown argument: $1 (use --help)" ;;
    esac
done

if [ -z "$VERSION" ]; then
    [ -f "$ROOT/rootfs-overlay/etc/enginex/version.txt" ] || die "missing version.txt and --version not provided"
    VERSION=$(tr -d ' \t\r\n' < "$ROOT/rootfs-overlay/etc/enginex/version.txt")
fi
case "$VERSION" in
    ''|*[!0-9.]*) die "version must be digits and dots, got: $VERSION" ;;
esac

TAG=${RELEASE_TAG_OPT:-${RELEASE_TAG:-v$VERSION}}
case "$TAG" in
    "v$VERSION"|"v$VERSION-r"[1-9]|"v$VERSION-r"[1-9][0-9]) ;;
    *) die "release tag must be v$VERSION or v$VERSION-rN, got: $TAG" ;;
esac

[ -n "$OUT" ] || OUT="$ROOT/out/prime4plus-$VERSION"
[ ! -e "$OUT" ] || die "$OUT exists; refusing to overwrite"

resolve_path() {
    _rp_dir=$(cd "$(dirname "$1")" 2>/dev/null && pwd -P) || die "invalid path: $1"
    printf '%s/%s\n' "$_rp_dir" "$(basename "$1")"
}

[ -z "$FW_IMG" ] || { [ -f "$FW_IMG" ] || die "missing --fw-img: $FW_IMG"; FW_IMG=$(resolve_path "$FW_IMG"); }
[ -z "$QRC_DIR" ] || { [ -d "$QRC_DIR" ] || die "missing --qrc-dir: $QRC_DIR"; QRC_DIR=$(cd "$QRC_DIR" && pwd -P); }
[ -z "$PAGE_HISTORY" ] || { [ -f "$PAGE_HISTORY" ] || die "missing --history: $PAGE_HISTORY"; PAGE_HISTORY=$(resolve_path "$PAGE_HISTORY"); }
[ -z "$APFS_FUSE" ] || { [ -f "$APFS_FUSE" ] || die "missing --apfs-fuse: $APFS_FUSE"; APFS_FUSE=$(resolve_path "$APFS_FUSE"); }
[ -z "$LKLFUSE" ] || { [ -f "$LKLFUSE" ] || die "missing --lklfuse: $LKLFUSE"; LKLFUSE=$(resolve_path "$LKLFUSE"); }
[ -z "$FSCK_HFSPLUS" ] || { [ -f "$FSCK_HFSPLUS" ] || die "missing --fsck-hfsplus: $FSCK_HFSPLUS"; FSCK_HFSPLUS=$(resolve_path "$FSCK_HFSPLUS"); }
[ -z "$AACENC" ] || { [ -f "$AACENC" ] || die "missing --aacenc: $AACENC"; AACENC=$(resolve_path "$AACENC"); }

OUT_PARENT=$(dirname "$OUT")
mkdir -p "$OUT_PARENT"
OUT="$(cd "$OUT_PARENT" && pwd -P)/$(basename "$OUT")"
[ ! -e "$OUT" ] || die "$OUT exists; refusing to overwrite"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/enginex-p4p-build.XXXXXX")
cleanup() {
    rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

verify_armhf_elf() {
    _elf=$1
    _label=$2
    [ -f "$_elf" ] || die "missing expected ELF ($_label): $_elf"
    if command -v arm-linux-gnueabihf-readelf >/dev/null 2>&1; then
        _re=arm-linux-gnueabihf-readelf
    elif command -v readelf >/dev/null 2>&1; then
        _re=readelf
    else
        python3 -I - "$_elf" "$_label" <<'PY'
import sys
from pathlib import Path
data = Path(sys.argv[1]).read_bytes()
if len(data) < 20 or data[:4] != b'\x7fELF' or data[4] != 1 or int.from_bytes(data[18:20], 'little') != 40:
    raise SystemExit(f'expected 32-bit ARM ELF for {sys.argv[2]}: {sys.argv[1]}')
PY
        return 0
    fi
    _hdr=$("$_re" -h "$_elf")
    printf '%s\n' "$_hdr" | grep -Eq 'Class:[[:space:]]+ELF32' || die "expected ELF32 for $_label: $_elf"
    printf '%s\n' "$_hdr" | grep -q 'Machine:.*ARM' || die "expected ARM ELF for $_label: $_elf"
}

cd "$ROOT"

# 1. Obtain & verify official PRIME4PLUS-5.4.0-Update.img if needed (or supplied).
if [ -z "$FW_IMG" ] && [ -z "$QRC_DIR" ]; then
    log "Downloading official PRIME4PLUS-5.4.0-Update.img..."
    command -v curl >/dev/null 2>&1 || die "curl is required to download official firmware (or pass --fw-img / --qrc-dir)"
    FW_IMG="$WORK/PRIME4PLUS-5.4.0-Update.img"
    curl -fsSL --retry 3 -o "$FW_IMG.part" "$OFFICIAL_FW_URL"
    mv "$FW_IMG.part" "$FW_IMG"
fi

if [ -n "$FW_IMG" ]; then
    log "Verifying official PRIME4PLUS-5.4.0-Update.img SHA-256..."
    got_fw_sha=$(sha256sum "$FW_IMG" | awk '{print $1}')
    if [ "$got_fw_sha" != "$OFFICIAL_FW_SHA256" ]; then
        die "PRIME4PLUS-5.4.0-Update.img SHA-256 mismatch: got $got_fw_sha, want $OFFICIAL_FW_SHA256"
    fi
fi

# 2. Extract 5.4.0 QRC via qemu-arm + qrc_dump.so if --qrc-dir was not supplied.
if [ -z "$QRC_DIR" ]; then
    log "Extracting official PRIME 4+ 5.4.0 rootfs and QRC..."
    command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1 || die "arm-linux-gnueabihf-gcc required for QRC extraction"
    command -v qemu-arm >/dev/null 2>&1 || die "qemu-arm required for QRC extraction"
    command -v debugfs >/dev/null 2>&1 || die "debugfs required for QRC extraction"
    python3 -I - "$FW_IMG" "$WORK/rootfs.ext2" <<'PY'
import hashlib, lzma, shutil, sys
from pathlib import Path
sys.path.insert(0, 'tools/az01-packer')
import az0x_packer


class BoundedHashReader:
    def __init__(self, f, size, hasher, prefix=b''):
        self._f = f
        self._rem = size
        self._h = hasher
        self._buf = prefix

    def read(self, n=-1):
        out = bytearray()
        if self._buf:
            if n is None or n < 0 or n >= len(self._buf):
                out.extend(self._buf)
                self._buf = b''
            else:
                out.extend(self._buf[:n])
                self._buf = self._buf[n:]
                return bytes(out)
        while self._rem > 0:
            want = self._rem if n is None or n < 0 else (n - len(out))
            if want <= 0:
                break
            chunk = self._f.read(min(want, 1048576, self._rem))
            if not chunk:
                raise SystemExit('unexpected EOF reading rootfs record')
            self._rem -= len(chunk)
            self._h.update(chunk)
            out.extend(chunk)
            if n is not None and n >= 0:
                break
        return bytes(out)

    def drain(self):
        while self._rem > 0:
            chunk = self._f.read(min(1048576, self._rem))
            if not chunk:
                raise SystemExit('unexpected EOF reading rootfs record')
            self._rem -= len(chunk)
            self._h.update(chunk)


img_path, out_path = Path(sys.argv[1]), Path(sys.argv[2])
with img_path.open('rb') as f:
    hdr = az0x_packer.parse_header(f.read(az0x_packer.HEADER_SIZE))
    recs = [r for r in hdr['records'] if r['magic'] == 'PART' and r['name'] == 'rootfs']
    if len(recs) != 1:
        raise SystemExit(f'expected 1 rootfs record in AZ0x image, got {len(recs)}')
    rec = recs[0]
    f.seek(rec['offset'])
    h = hashlib.sha256()
    head = f.read(min(6, rec['size']))
    if len(head) < min(6, rec['size']):
        raise SystemExit('unexpected EOF reading rootfs record')
    h.update(head)
    reader = BoundedHashReader(f, rec['size'] - len(head), h, prefix=head)
    is_xz = head.startswith(b'\xfd7zXZ\x00')
    with out_path.open('wb') as out:
        if is_xz:
            with lzma.open(reader, 'rb') as xf:
                shutil.copyfileobj(xf, out, 1048576)
        else:
            shutil.copyfileobj(reader, out, 1048576)
    reader.drain()
    if h.hexdigest() != rec['sha256']:
        raise SystemExit('rootfs record SHA-256 mismatch inside AZ0x container')
PY
    mkdir -p "$WORK/tree"
    debugfs -R "rdump / \"$WORK/tree\"" "$WORK/rootfs.ext2" >/dev/null 2>&1
    rm -f "$WORK/rootfs.ext2"
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$WORK/qrc_dump.so" tools/ui-mod/qrc_dump.c -ldl
    chmod 0755 "$WORK" "$WORK/tree"
    python3 -I tools/ui-mod/extract_qrc.py --tree "$WORK/tree" --preload "$WORK/qrc_dump.so" --out "$WORK/qrc" >/dev/null
    rm -rf "$WORK/tree" "$WORK/qrc_dump.so"
    QRC_DIR="$WORK/qrc"
fi

# 3. Render versioned PRIME 4+ splash PNG when official firmware image is available.
SPLASH_PNG=""
if [ -n "$FW_IMG" ]; then
    log "Rendering PRIME 4+ splash screen for $VERSION..."
    python3 -I - "$FW_IMG" "$WORK/stock-splash.bin" <<'PY'
import hashlib, sys
from pathlib import Path
sys.path.insert(0, 'tools/az01-packer')
import az0x_packer

img_path, out_path = Path(sys.argv[1]), Path(sys.argv[2])
with img_path.open('rb') as f:
    hdr = az0x_packer.parse_header(f.read(az0x_packer.HEADER_SIZE))
    recs = [r for r in hdr['records'] if r['magic'] == 'PART' and r['name'] == 'splash']
    if not recs:
        raise SystemExit('no PART splash record in AZ0x image')
    rec = recs[0]
    f.seek(rec['offset'])
    blob = f.read(rec['size'])
    if len(blob) != rec['size'] or hashlib.sha256(blob).hexdigest() != rec['sha256']:
        raise SystemExit('splash record SHA-256 mismatch inside AZ0x container')
    out_path.write_bytes(blob)
PY
    python3 -I tools/splash/splash_tool.py render --preset enginex-logo --stock "$WORK/stock-splash.bin" --version "$VERSION" \
        --png "$WORK/splash.png" --version-png "$WORK/splash-version.png" \
        --prologue-version-png "$WORK/splash-prologue-version.png" >/dev/null
    SPLASH_PNG="$WORK/splash.png"
fi

# 4. Compile armhf Go suite and Cortex-A17 NEON C hooks (+ optional fs helpers & enginex-aacenc).
log "Building armhf enginex-suite (GOARM=7)..."
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1" \
    -o "$WORK/enginex-suite" ./cmd/enginex-suite

mkdir -p "$WORK/hooks32"
log "Building armhf Cortex-A17 NEON libengine-ui-hook.so and libedisksd-hook.so..."
OUT="$WORK/hooks32/libengine-ui-hook.so" sh tools/ui-mod/build.sh
OUT="$WORK/hooks32/libedisksd-hook.so" sh tools/edisksd-hook/build.sh

if [ -z "$FSCK_HFSPLUS" ]; then
    log "Building static armhf fsck.hfsplus..."
    BUILD_ROOT="$WORK/hfs-build" OUTPUT_ROOT="$WORK/hfs-out" bash kernel-modules/build_modules.sh tools >/dev/null
    FSCK_HFSPLUS="$WORK/hfs-out/sbin/fsck.hfsplus"
fi

if [ "$BUILD_FS_HELPERS" -eq 1 ]; then
    if [ -z "$LKLFUSE" ]; then
        log "Building armhf lklfuse (LKL HFS+ FUSE helper)..."
        mkdir -p "$WORK/lklfuse-build"
        if [ -d prototypes/hfs-lkl/.build/src ]; then
            cp -a prototypes/hfs-lkl/.build/src "$WORK/lklfuse-build/src"
        fi
        BUILD_ROOT="$WORK/lklfuse-build" OUTPUT_ROOT="$WORK/lklfuse-out" bash prototypes/hfs-lkl/build_lklfuse.sh >/dev/null
        LKLFUSE="$WORK/lklfuse-out/bin/lklfuse"
        [ -x "$LKLFUSE" ] || die "built lklfuse missing or not executable: $LKLFUSE"
    fi
    if [ -z "$APFS_FUSE" ]; then
        log "Building static armhf apfs-fuse (APFS FUSE helper)..."
        BUILD_ROOT="$WORK/apfs-fuse-build" OUTPUT_ROOT="$WORK/apfs-fuse-out" bash tools/apfs-fuse/build_apfs_fuse.sh >/dev/null
        APFS_FUSE="$WORK/apfs-fuse-out/bin/apfs-fuse"
        [ -x "$APFS_FUSE" ] || die "built apfs-fuse missing or not executable: $APFS_FUSE"
    fi
fi

if [ -z "$AACENC" ]; then
    log "Building armhf enginex-aacenc (if FFmpeg 4.4.3 headers available/fetchable)..."
    if OUT="$WORK/hooks32/enginex-aacenc" sh tools/aacenc/build.sh; then
        AACENC="$WORK/hooks32/enginex-aacenc"
    elif [ "$REQUIRE_AACENC" -eq 1 ]; then
        die "enginex-aacenc build failed (--require-aacenc set); pass --aacenc <path> or FFMPEG_HEADERS=<dir>"
    else
        printf 'build-prime4plus: warning: enginex-aacenc build skipped (FFmpeg 4.4.3 headers unavailable); pass --aacenc <path> or FFMPEG_HEADERS=<dir> to include it\n' >&2
    fi
fi

log "Building armhf streaming decoder, DVS decoder and static start-up player..."
OUT="$WORK/hooks32/enginex-avdec" sh tools/avdec/build.sh
OUT="$WORK/hooks32/enginex-dvsd" sh tools/dvs/build.sh
OUT="$WORK/hooks32/enginex-bootvid" sh tools/bootvid/build.sh

# 5. Build PRIME 4+ 5.4.0 UI packs.
log "Building PRIME 4+ 5.4.0 UI packs..."
set -- --release --qrc "$QRC_DIR" --out "$WORK/packs"
if [ -n "$SPLASH_PNG" ]; then
    set -- "$@" --splash "$SPLASH_PNG" --splash-version "$WORK/splash-version.png" \
        --splash-prologue-version "$WORK/splash-prologue-version.png"
fi
# The archive contains previously released pages and lives on the build host, not in git.
if [ -n "$PAGE_HISTORY" ]; then
    set -- "$@" --history "$PAGE_HISTORY"
else
    log "No page history supplied; older Mods cannot rebase their changes onto newer pages."
fi
PRIME4PLUS_FILM_ONLY=1 python3 tools/ui-mod/build_packs.py "$@" >/dev/null

# 6. Assemble PRIME4PLUS Data Bundle (.tar.gz) & Update.img.
log "Packaging PRIME4PLUS-$VERSION data bundle and Update.img..."
set -- "$VERSION" \
    --release-tag "$TAG" \
    --prefix "$MODEL_PREFIX" \
    --suite "$WORK/enginex-suite" \
    --hook "$WORK/hooks32/libengine-ui-hook.so" \
    --edisksd-hook "$WORK/hooks32/libedisksd-hook.so" \
    --fsck-hfsplus "$FSCK_HFSPLUS" \
    --avdec "$WORK/hooks32/enginex-avdec" \
    --dvsd "$WORK/hooks32/enginex-dvsd" \
    --bootvid "$WORK/hooks32/enginex-bootvid" \
    --usb-audio "$ROOT/rootfs-overlay/usr/sbin/enginex-usb-audio" \
    --ui-packs "$WORK/packs.tar.gz" \
    --out "$WORK/bundle-$MODEL_PREFIX"
[ -z "$APFS_FUSE" ] || set -- "$@" --apfs-fuse "$APFS_FUSE"
[ -z "$LKLFUSE" ] || set -- "$@" --lklfuse "$LKLFUSE" --require-lklfuse
[ -z "$AACENC" ] || set -- "$@" --aacenc "$AACENC"
PRIME4PLUS_FILM_ONLY=1 python3 tools/az01-packer/build-data-bundle.py "$@" >/dev/null

mkdir -p "$OUT"
# The inner bundle keeps its version-only name. Match the revision suffixes
# emitted by build-data-bundle.py and build-installer.sh, including -r01.
REV=${TAG#"v$VERSION"}
[ -z "$REV" ] || REV=$(printf '%s%02d' -r "${REV#-r}")
BUNDLE_NAME="${MODEL_PREFIX}-${VERSION}-EngineX-OS-Data-Bundle.tar.gz"
IMG_NAME="${MODEL_PREFIX}-${VERSION}-EngineX-OS-${MODEL_SLUG}${REV}-Update.img"
cp "$WORK/bundle-$MODEL_PREFIX/$BUNDLE_NAME" "$OUT/$BUNDLE_NAME"
cp "$WORK/bundle-$MODEL_PREFIX/$IMG_NAME" "$OUT/$IMG_NAME"
printf '%s\n' "$TAG" > "$OUT/RELEASE-TAG.txt"

# 7. Build cross-platform EngineX-Installer archives unless --skip-installers.
if [ "$SKIP_INSTALLERS" -eq 0 ]; then
    log "Building EngineX-Installer-$VERSION$REV host archives..."
    PRIME4PLUS_INSTALLER=1 sh tools/az01-packer/build-installer.sh "$VERSION" "$OUT" >/dev/null
fi

# 8. Write combined SHA256SUMS.txt covering every generated artifact.
(
    cd "$OUT"
    set -- "$IMG_NAME" "$BUNDLE_NAME"
    for f in EngineX-Installer-"$VERSION$REV"-*; do
        [ -e "$f" ] && set -- "$@" "$f"
    done
    set -- "$@" RELEASE-TAG.txt
    sha256sum "$@" > SHA256SUMS.txt
    rm -f SHA256SUMS.txt.sig
)

# 9. Self-check all generated outputs.
log "Self-checking PRIME 4+ artifacts..."
python3 -I - "$OUT/$IMG_NAME" "$OUT/$BUNDLE_NAME" "$MODEL_PREFIX" "$VERSION" <<'PY'
import hashlib, sys
from pathlib import Path

img_path, tar_path, want_prefix, want_ver = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3], sys.argv[4]
raw = img_path.read_bytes()
tar_bytes = tar_path.read_bytes()
if len(raw) <= 128:
    raise SystemExit(f'{img_path}: image too short ({len(raw)} bytes)')
head_lines = raw[:128].rstrip(b'\x00').decode('ascii').split('\n')
if len(head_lines) < 4:
    raise SystemExit(f'{img_path}: malformed 128-byte header: {head_lines!r}')
magic, hdr_sha, prefix, ver = head_lines[:4]
if magic != 'ENGINEX_DATA_BUNDLE_IMG_V1':
    raise SystemExit(f'{img_path}: bad header magic {magic!r}')
if prefix != want_prefix or ver != want_ver:
    raise SystemExit(f'{img_path}: header mismatch prefix={prefix!r} ver={ver!r}')
payload = raw[128:]
got_sha = hashlib.sha256(payload).hexdigest()
if got_sha != hdr_sha:
    raise SystemExit(f'{img_path}: payload SHA-256 mismatch (header={hdr_sha}, payload={got_sha})')
if payload != tar_bytes:
    raise SystemExit(f'{img_path}: payload differs from {tar_path}')
PY

mkdir -p "$WORK/verify-bundle"
tar -xzf "$OUT/$BUNDLE_NAME" -C "$WORK/verify-bundle"
TOP_DIR="$WORK/verify-bundle/${MODEL_PREFIX}-${VERSION}-EngineX-OS-Data-Bundle"
[ -d "$TOP_DIR" ] || die "missing top-level bundle directory in $BUNDLE_NAME"
(cd "$TOP_DIR" && sha256sum -c SHA256SUMS >/dev/null) || die "inner bundle SHA256SUMS check failed"
[ "$(tr -d '\r\n' < "$TOP_DIR/model")" = "$MODEL_PREFIX" ] || die "bundle model marker mismatch"
[ -x "$TOP_DIR/bin/enginex-usb-audio" ] || die "missing executable bin/enginex-usb-audio in bundle"
[ "$(cat "$TOP_DIR/release-tag")" = "$TAG" ] || die "bundle release tag mismatch"
# Check the payload actually installed by OTA, not just the source assets.
# A retired intro in an old input archive must not survive repackaging.
python3 -I - "$TOP_DIR/ui-packs.tar" <<'PY'
import sys, tarfile
from pathlib import Path

assets = Path("tools/ui-mod/icons/splash/clips")
boot = "icons/splash/1280x800/"
expected = {
    "icons/splash/bootvid.frag.qsb": (assets.parent / "bootvid.frag.qsb").read_bytes(),
    boot + "start.mp4": (assets / "prime4plus-start.mp4").read_bytes(),
    boot + "start.ovl": b"EXSTART1" + bytes(4),
    "packs/shared/Skins/Embedded/img/SplashScreen.png": (assets / "prime4plus-still.png").read_bytes(),
}
saw_handoff = False
with tarfile.open(sys.argv[1]) as packs:
    for member in packs:
        name = member.name.removeprefix("./")
        if name == boot + "intro.mp4":
            raise SystemExit("legacy fallback film still present")
        if member.isfile() and name.startswith("icons/splash/") and name not in expected:
            raise SystemExit(f"unexpected legacy splash asset: {name}")
        if member.isfile() and name.endswith("/Items/SplashScreen.qml"):
            page = packs.extractfile(member).read()
            if any(token in page for token in (b"scBootAnimLandscape", b"scBootAnimPortrait", b"field_canvas", b"finale_bg", b"end_still")):
                raise SystemExit(f"legacy field scene in {name}")
            if name == "packs/en/Skins/Embedded/Items/SplashScreen.qml":
                saw_handoff = (b"scBootAnim.filmRuns ? scBootAnimRunning : null" in page and
                               b"scBootFilmSwitch.implicitHeight > 1" in page and
                               b"bootvid.frag.qsb" in page and b"splashCustomScene" in page)
        if name in expected:
            if not member.isfile() or packs.extractfile(member).read() != expected[name]:
                raise SystemExit(f"wrong PRIME 4+ start asset: {name}")
            expected[name] = None  # duplicate names will also fail the comparison
if not saw_handoff:
    raise SystemExit("missing PRIME 4+ running film handoff or custom scene")
if any(expected.values()):
    raise SystemExit("incomplete PRIME 4+ start assets")
print("PRIME 4+ splash: running-film shader and custom scene preserved; no legacy sprites or field components")
print("PRIME 4+ start film, zero-sprite title and matching still verified; no legacy intro")
PY
set -- enginex-suite enginex-avdec enginex-dvsd enginex-bootvid fsck.hfsplus
[ -z "$AACENC" ] || set -- "$@" enginex-aacenc
[ -z "$APFS_FUSE" ] || set -- "$@" apfs-fuse
[ -z "$LKLFUSE" ] || set -- "$@" lklfuse
for helper do
    [ -x "$TOP_DIR/bin/$helper" ] || die "missing executable bin/$helper in bundle"
    verify_armhf_elf "$TOP_DIR/bin/$helper" "bundle/bin/$helper"
done
verify_armhf_elf "$TOP_DIR/lib/libengine-ui-hook.so" "bundle/lib/libengine-ui-hook.so"
verify_armhf_elf "$TOP_DIR/lib/libedisksd-hook.so" "bundle/lib/libedisksd-hook.so"
(cd "$OUT" && sha256sum -c SHA256SUMS.txt >/dev/null) || die "outer SHA256SUMS.txt check failed"

if [ "$SKIP_INSTALLERS" -eq 0 ]; then
    sh tools/az01-packer/check-release-manifest.sh --prime4plus "$OUT"
fi

log "PRIME 4+ build complete in $OUT:"
ls -lh "$OUT"
