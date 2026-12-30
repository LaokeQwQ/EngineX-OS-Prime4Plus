#!/bin/sh
# Builds every model's EngineX OS upgrade image from one set of official images.
# Run from the repository root on the build host (never on the deck):
#   sh tools/az01-packer/build-release.sh <version> <fw-dir> <public-key> <fsck.hfsplus> <out-dir>
# Each official AZ01 group is patched once and copied under each model's name:
# Engine finds an image on USB by <PREFIX>-<digits and dots>-...Update.img. A same-version re-release has its number behind
# the board, ...-JP07-r02-Update.img, so that two downloads can be told apart (discussion 554). Always two digits: of several
# files of one version Engine takes the last by name (tried in the real 5.4.0 Engine), and r9 would come after r10.
set -eu
VERSION=${1:?version, e.g. 5.0.4.1}
FW=${2:?directory with the official <PREFIX>-<base>-Update.img files, one base version}
KEY=${3:?one SSH public key for a private build, or "none" for public releases (#46)}
FSCK=${4:?static ARMv7 fsck.hfsplus}
OUT=${5:?new output directory outside any git worktree}
case $VERSION in *[!0-9.]*|'') echo "version must be digits and dots" >&2; exit 2 ;; esac
ONLY_GROUP=${ONLY_GROUP:-}
case $ONLY_GROUP in
    ''|SC5000|SC6000|PRIME4) ;;
    *) echo "ONLY_GROUP must be SC5000, SC6000 or PRIME4 when set" >&2; exit 2 ;;
esac
# The tag of the GitHub Release this build is for. A same-version re-release keeps <version>
# and sets RELEASE_TAG=v<version>-rN: decks compare the tag of a release with the one baked
# in here, so they are offered the re-release once and not again after installing it.
TAG=${RELEASE_TAG:-v$VERSION}
case $TAG in "v$VERSION"|"v$VERSION-r"[1-9]|"v$VERSION-r"[1-9][0-9]) ;; *) echo "RELEASE_TAG must be v$VERSION or v$VERSION-rN" >&2; exit 2 ;; esac
REV=${TAG#"v$VERSION"}
[ -z "$REV" ] || REV=$(printf -- '-r%02d' "${REV#-r}") # "" or -rNN
[ ! -e "$OUT" ] || { echo "$OUT exists; refusing to overwrite" >&2; exit 2; }
[ -z "${LKLFUSE:-}" ] || [ -x "$LKLFUSE" ] || { echo "missing executable LKLFUSE: $LKLFUSE" >&2; exit 2; }
[ -z "${APFS_FUSE:-}" ] || [ -x "$APFS_FUSE" ] || { echo "missing executable APFS_FUSE: $APFS_FUSE" >&2; exit 2; }
# A public release is signed (#239) and decks check the signature against the keys embedded in this
# build: without one, every deck would refuse the update. Stop before the long build, not after it.
if [ "$KEY" = none ]; then
    CGO_ENABLED=0 go run ./cmd/enginex-sign --list-keys >/dev/null ||
        { echo "no trusted release public key in internal/releasesig/keys.go; a public release would be refused by every deck (#239)" >&2; exit 2; }
fi
ROOT=$(pwd)
KEYARG=$KEY; [ "$KEY" != none ] || KEYARG=
WORK=$(mktemp -d)
p1=''; p2=''; p3=''
cleanup() {
    for _pid in $p1 $p2 $p3; do
        [ -n "$_pid" ] || continue
        kill "$_pid" 2>/dev/null || :
    done
    for _pid in $p1 $p2 $p3; do
        [ -n "$_pid" ] || continue
        wait "$_pid" 2>/dev/null || :
    done
    rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
# The official base, e.g. 5.3.0: every image in $FW must carry the same one.
BASE=$(cd "$FW" && ls *-Update.img | sed -n 's/^SC5000-\([0-9.]*\)-Update\.img$/\1/p')
[ -n "$BASE" ] && [ "$(echo "$BASE" | wc -l)" = 1 ] || { echo "need exactly one SC5000-<base>-Update.img in $FW" >&2; exit 2; }

# 1. One static ARMv7 binary for all five tools, and the UI packs.
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1" -o "$WORK/enginex-suite" ./cmd/enginex-suite
# QML comes straight from the base image's Engine, so a new base needs no hand-made qrc tree.
if [ -z "${QRC:-}" ]; then
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$WORK/qrc_dump.so" tools/ui-mod/qrc_dump.c -ldl
    python3 -I tools/ui-mod/extract_qrc.py --image "$FW/SC5000-$BASE-Update.img" --preload "$WORK/qrc_dump.so" --out "$WORK/qrc" >/dev/null
    QRC=$WORK/qrc
fi
# The EngineX start-up screen, drawn for THIS version (the EngineX logo lockup with grey version
# digits, the start animation's first frame): Engine's own start screen in the UI packs (1) and each
# firmware group's splash partition (2, keeping that group's stock framebuffer orientation, #226), so
# the deck shows EngineX from power-on and the animation opens on the same picture.
# A committed picture kept showing "5.3.0.3" on 5.3.0.4. Digits it cannot draw stop the build.
extract_stock_splash() {
    python3 -I - "$1" "$2" <<'PY'
import sys
from pathlib import Path
sys.path.insert(0, 'tools/az01-packer')
import az01_packer
Path(sys.argv[2]).write_bytes(az01_packer.Image(Path(sys.argv[1]).read_bytes()).payload('splash'))
PY
}
extract_stock_splash "$FW/SC5000-$BASE-Update.img" "$WORK/stock-splash.bin"
python3 -I tools/splash/splash_tool.py render --preset enginex-logo --stock "$WORK/stock-splash.bin" --version "$VERSION" \
    --png "$WORK/splash.png" --portrait-png "$WORK/splash-portrait.png" --version-png "$WORK/splash-version.png" \
    --prologue-version-png "$WORK/splash-prologue-version.png" >/dev/null
# The screens of the versions before this one. A Mod that changes a screen brings a copy of it from the version it was made for; with
# these the deck puts only what its author has changed onto the screen of today, and the Mod need not be built anew for every version.
PAGE_HISTORY=${PAGE_HISTORY:-$FW/../page-history.tar.xz}
if [ -f "$PAGE_HISTORY" ]; then
    set -- --history "$PAGE_HISTORY"
elif [ "$KEY" = none ]; then
    echo "missing the screens of the released versions: $PAGE_HISTORY (tools/ui-mod/page_history.py)" >&2; exit 2
else
    echo "no $PAGE_HISTORY: Mods made for an older version take back what is new on their screens" >&2; set --
fi
python3 tools/ui-mod/build_packs.py "$@" --release --qrc "$QRC" --splash "$WORK/splash.png" \
    --splash-portrait "$WORK/splash-portrait.png" --splash-version "$WORK/splash-version.png" \
    --splash-prologue-version "$WORK/splash-prologue-version.png" --out "$WORK/packs" >/dev/null
STAGE=$WORK/overlay
cp -a rootfs-overlay "$STAGE"
rm -f "$STAGE/README.md"
printf '%s\n' "$TAG" > "$STAGE/etc/enginex/release-tag"
mkdir -p "$STAGE/usr/share/enginex" "$STAGE/usr/sbin"
# BusyBox xzcat on the deck rejects BCJ filters; lc/lp/pb suit 32-bit ARM code.
# The 8 MiB dictionary keeps the deck's decoder memory as it was with -6.
xz -T0 --check=crc32 --lzma2=preset=9e,dict=8MiB,lc=0,lp=2,pb=2 -c "$WORK/enginex-suite" > "$STAGE/usr/share/enginex/enginex-suite.xz"
# Gen-1 models are all 1280x800 landscape; strip unused 800x1280 portrait splash/video
# assets from Gen-1 ui-packs.tar.xz to preserve rootfs.ext2 headroom above GEN1_MIN_FREE_KIB.
# Their film is the start film (enginex-start-film.service), which must be there before /data has the packs: it lies beside them,
# and there is no room for the other clip as well. Nor for the largest picture of the start that Engine's screen draws by itself
# (0.7 MB): the hook tells a first-generation screen either "the film runs" or "the still picture", never to draw (bootvid_hook.h).
python3 - "$WORK/packs.tar.gz" <<'PY' | xz -T0 --check=crc32 --lzma2=preset=9e,dict=8MiB -c > "$STAGE/usr/share/enginex/ui-packs.tar.xz"
import sys, tarfile
src_path = sys.argv[1]
drop_prefixes = ('icons/splash/800x1280', 'icons/splash/clips')
drop_exact = {'packs/shared/Skins/Embedded/img/SplashScreen_portrait.png', 'icons/splash/1280x800/intro.mp4', 'icons/splash/1280x800/field_canvas.jpg'}
with tarfile.open(src_path, 'r:gz') as src, tarfile.open(fileobj=sys.stdout.buffer, mode='w|', format=tarfile.PAX_FORMAT) as dst:
    for m in src.getmembers():
        n = m.name.lstrip('./')
        if n in drop_exact or any(n == p or n.startswith(p + '/') for p in drop_prefixes):
            continue
        dst.addfile(m, src.extractfile(m) if m.isfile() else None)
PY
python3 - "$WORK/packs.tar.gz" "$STAGE/usr/share/enginex/start-film" <<'PY'
import importlib.util, sys, tarfile
from pathlib import Path
spec = importlib.util.spec_from_file_location('build_data_bundle', 'tools/az01-packer/build-data-bundle.py')
bundle = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bundle)
with tarfile.open(sys.argv[1]) as packs:
    film = bundle.start_film_files(packs, packs.getmembers(), False)
if not film:
    sys.exit('no start film: its clip or the version pictures are missing')
out = Path(sys.argv[2])
out.mkdir(parents=True)
for name, data in film.items():
    (out / Path(name).name).write_bytes(data)
PY
install -m 0755 "$FSCK" "$STAGE/usr/sbin/fsck.hfsplus"
# The live stream's SHOUTcast mode: a ~10 KB front end over the AAC encoder of the stock libavcodec
# (tools/aacenc). stream-sync looks for it next to itself, then here.
OUT=$WORK/enginex-aacenc sh tools/aacenc/build.sh
OUT=$WORK/enginex-avdec sh tools/avdec/build.sh
OUT=$WORK/enginex-dvsd sh tools/dvs/build.sh
BOOTVID_PATH=${BOOTVID:-}
if [ -z "$BOOTVID_PATH" ]; then
    OUT=$WORK/enginex-bootvid sh tools/bootvid/build.sh
    BOOTVID_PATH=$WORK/enginex-bootvid
fi
readelf -h "$BOOTVID_PATH" | grep -Eq 'Class:[[:space:]]+ELF32' &&
readelf -h "$BOOTVID_PATH" | grep -q 'Machine:.*ARM' || { echo "expected 32-bit ARM enginex-bootvid: $BOOTVID_PATH" >&2; exit 2; }
if readelf -l "$BOOTVID_PATH" | grep -q INTERP; then echo "enginex-bootvid must be static: $BOOTVID_PATH" >&2; exit 2; fi
mkdir -p "$STAGE/usr/local/lib/enginex"
install -m 0755 "$WORK/enginex-aacenc" "$STAGE/usr/local/lib/enginex/enginex-aacenc"
install -m 0755 "$WORK/enginex-avdec" "$STAGE/usr/local/lib/enginex/enginex-avdec"
install -m 0755 "$WORK/enginex-dvsd" "$STAGE/usr/local/lib/enginex/enginex-dvsd"
install -m 0755 "$BOOTVID_PATH" "$STAGE/usr/local/lib/enginex/enginex-bootvid"
# Gen-1 LoadPin loads modules only from the rootfs: without hfsplusx.ko every HFS+ stick stays read-only.
# Built here for the base image's own kernel (cached across builds) unless HFSPLUSX_KO names one.
HFSPLUSX=${HFSPLUSX_KO:-}
if [ -z "$HFSPLUSX" ]; then
    python3 tools/az01-packer/az01_packer.py unpack "$FW/SC5000-$BASE-Update.img" --output "$WORK/stock-SC5000" >/dev/null
    bash kernel-modules/build-release-module.sh "$WORK/stock-SC5000/rootfs.ext2" "$WORK/hfsplusx.ko"
    rm -rf "$WORK/stock-SC5000"
    HFSPLUSX=$WORK/hfsplusx.ko
fi
readelf -h "$HFSPLUSX" | grep -q 'Machine:.*ARM' || { echo "expected 32-bit ARM module: $HFSPLUSX" >&2; exit 2; }
PATH="$PATH:/usr/sbin:/sbin" modinfo -F name "$HFSPLUSX" | grep -qx hfsplusx || { echo "unexpected module name in $HFSPLUSX" >&2; exit 2; }
krel=$(PATH="$PATH:/usr/sbin:/sbin" modinfo -F vermagic "$HFSPLUSX" | awk '{print $1}')
[ -n "$krel" ] || { echo "missing vermagic in $HFSPLUSX" >&2; exit 2; }
mkdir -p "$STAGE/usr/lib/modules/$krel/extra"
install -m 0644 "$HFSPLUSX" "$STAGE/usr/lib/modules/$krel/extra/hfsplusx.ko"
# Read-only APFS sticks: the edisksd hook runs apfs-fuse (FUSE is built into the Gen-1 kernel, APFS is not).
# Static armhf, built from pinned sources plus tools/apfs-fuse/patches unless APFS_FUSE names one.
APFS_FUSE_PATH=${APFS_FUSE:-}
if [ -z "$APFS_FUSE_PATH" ]; then
    BUILD_ROOT="$WORK/apfs-fuse-build" OUTPUT_ROOT="$WORK/apfs-fuse-out" bash tools/apfs-fuse/build_apfs_fuse.sh >/dev/null
    APFS_FUSE_PATH=$WORK/apfs-fuse-out/bin/apfs-fuse
fi
readelf -h "$APFS_FUSE_PATH" | grep -Eq 'Class:[[:space:]]+ELF32' &&
readelf -h "$APFS_FUSE_PATH" | grep -q 'Machine:.*ARM' || { echo "expected 32-bit ARM apfs-fuse: $APFS_FUSE_PATH" >&2; exit 2; }
if readelf -l "$APFS_FUSE_PATH" | grep -q INTERP; then echo "apfs-fuse must be static: $APFS_FUSE_PATH" >&2; exit 2; fi
mkdir -p "$STAGE/usr/bin"
install -m 0755 "$APFS_FUSE_PATH" "$STAGE/usr/bin/apfs-fuse"
find "$STAGE/usr/share/enginex" -type f -exec chmod 0644 {} +

# Rebuild the 32-bit hooks before ONLY_GROUP so SC5000-only test builds never ship stale committed .so files.
mkdir -p "$WORK/hooks32"
OUT=$WORK/hooks32/libengine-ui-hook.so sh tools/ui-mod/build.sh
OUT=$WORK/hooks32/libedisksd-hook.so sh tools/edisksd-hook/build.sh
install -m 0755 "$WORK/hooks32/libengine-ui-hook.so" "$STAGE/etc/enginex/libengine-ui-hook.so"
install -m 0755 "$WORK/hooks32/libengine-ui-hook.so" "$STAGE/usr/local/lib/enginex/libengine-ui-hook.so"
install -m 0755 "$WORK/hooks32/libedisksd-hook.so" "$STAGE/etc/enginex/libedisksd-hook.so"

# 1b. Second generation: /data bundles. 6 armhf models share the 32-bit suite and hooks, AZ04 (PRIME 4 G2, SYSTEM ONE) needs arm64 ones.
# A single-group Gen-1 test build stops before these artifacts, which keeps the deck-test loop fast.
if [ -z "$ONLY_GROUP" ]; then
mkdir -p "$WORK/hooks64"
LKLFUSE_PATH=${LKLFUSE:-}
if [ -n "$LKLFUSE_PATH" ]; then
    [ -x "$LKLFUSE_PATH" ] || { echo "missing executable LKLFUSE: $LKLFUSE_PATH" >&2; exit 2; }
else
    mkdir -p "$WORK/lklfuse-build"
    if [ -d prototypes/hfs-lkl/.build/src ]; then
        cp -a prototypes/hfs-lkl/.build/src "$WORK/lklfuse-build/src"
    fi
    BUILD_ROOT="$WORK/lklfuse-build" OUTPUT_ROOT="$WORK/lklfuse-out" bash prototypes/hfs-lkl/build_lklfuse.sh >/dev/null
    LKLFUSE_PATH=$WORK/lklfuse-out/bin/lklfuse
fi
[ -x "$LKLFUSE_PATH" ] || { echo "missing armhf lklfuse for Gen-2: $LKLFUSE_PATH" >&2; exit 2; }
readelf -h "$LKLFUSE_PATH" | grep -q 'Machine:.*ARM' || { echo "expected 32-bit ARM lklfuse: $LKLFUSE_PATH" >&2; exit 2; }
if readelf -d "$LKLFUSE_PATH" | grep -q 'libfuse3'; then
    echo "lklfuse must link libfuse3 statically: $LKLFUSE_PATH" >&2; exit 2
fi
cp "$WORK/enginex-aacenc" "$WORK/hooks32/enginex-aacenc"
cp "$WORK/enginex-avdec" "$WORK/hooks32/enginex-avdec"
cp "$WORK/enginex-dvsd" "$WORK/hooks32/enginex-dvsd"
cp "$BOOTVID_PATH" "$WORK/hooks32/enginex-bootvid"
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1" -o "$WORK/enginex-suite-arm64" ./cmd/enginex-suite
CROSS64=aarch64-linux-gnu-; [ "$(uname -m)" != aarch64 ] || CROSS64=
CROSS=$CROSS64 OUT=$WORK/hooks64/libengine-ui-hook.so sh tools/ui-mod/build.sh
CROSS=$CROSS64 OUT=$WORK/hooks64/libedisksd-hook.so sh tools/edisksd-hook/build.sh
CROSS=$CROSS64 OUT=$WORK/hooks64/enginex-aacenc sh tools/aacenc/build.sh
CROSS=$CROSS64 OUT=$WORK/hooks64/enginex-avdec sh tools/avdec/build.sh
CROSS=$CROSS64 OUT=$WORK/hooks64/enginex-dvsd sh tools/dvs/build.sh
BOOTVID64_PATH=${BOOTVID64:-}
if [ -z "$BOOTVID64_PATH" ]; then
    CROSS=$CROSS64 OUT=$WORK/hooks64/enginex-bootvid sh tools/bootvid/build.sh
    BOOTVID64_PATH=$WORK/hooks64/enginex-bootvid
else
    install -m 0755 "$BOOTVID64_PATH" "$WORK/hooks64/enginex-bootvid"
fi
readelf -h "$WORK/hooks64/enginex-bootvid" | grep -Eq 'Class:[[:space:]]+ELF64' &&
readelf -h "$WORK/hooks64/enginex-bootvid" | grep -q 'Machine:.*AArch64' || { echo "expected AArch64 enginex-bootvid: $BOOTVID64_PATH" >&2; exit 2; }
if readelf -l "$WORK/hooks64/enginex-bootvid" | grep -q INTERP; then echo "arm64 enginex-bootvid must be static: $BOOTVID64_PATH" >&2; exit 2; fi
# Read-only APFS on AZ04 (docs/apfs-shadow.md): static arm64 driver packaged for PRIME 4 G2 / SYSTEM ONE
# only, off by default at runtime until opted in via "APFS drives (read-only, experimental)".
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$WORK/apfs-shadow-arm64" ./cmd/apfs-shadow
APFS_SHADOW_ARG="--apfs-shadow $WORK/apfs-shadow-arm64"
FSCK64_PATH=${FSCK64:-}
if [ -z "$FSCK64_PATH" ]; then
    for candidate in "$(dirname "$FSCK")/fsck.hfsplus-arm64" kernel-modules/out-arm64/sbin/fsck.hfsplus; do
        [ -x "$candidate" ] || continue
        FSCK64_PATH=$candidate
        break
    done
fi
if [ -z "$FSCK64_PATH" ]; then
    mkdir -p "$WORK/hfs64-build"
    if [ -d kernel-modules/.build/hfsprogs ]; then
        cp -a kernel-modules/.build/hfsprogs "$WORK/hfs64-src"
        CROSS_COMPILE=$CROSS64 BUILD_ROOT=$WORK/hfs64-build OUTPUT_ROOT=$WORK/hfs64-out HFS_TOOLS_SRC=$WORK/hfs64-src bash kernel-modules/build_modules.sh tools >/dev/null
    else
        CROSS_COMPILE=$CROSS64 BUILD_ROOT=$WORK/hfs64-build OUTPUT_ROOT=$WORK/hfs64-out bash kernel-modules/build_modules.sh tools >/dev/null
    fi
    FSCK64_PATH=$WORK/hfs64-out/sbin/fsck.hfsplus
fi
install -m 0755 "$FSCK64_PATH" "$WORK/hooks64/fsck.hfsplus"
fi

# 1c. EngineX boot splash (#118, #226). The firmware splash partition shows before Linux starts,
# and every update rewrites it, so an image carrying the stock one puts the stock picture back on
# the deck. Each official group renders its own splash.bin from that group's stock splash so panels
# whose raw framebuffer is rotated 180 degrees (90 deg CW vs 90 deg CCW) stay right-side up.
# The recovery splash stays stock.

# 2. One image per official group, copied to every model name of the group.
mkdir -p "$OUT"
build() { # <official image prefix> <model prefix> <release name>...
    base=$1; shift
    extract_stock_splash "$FW/$base-$BASE-Update.img" "$WORK/$base-stock-splash.bin"
    python3 -I tools/splash/splash_tool.py render --preset enginex-logo --stock "$WORK/$base-stock-splash.bin" \
        --version "$VERSION" --bin "$WORK/$base-splash.bin" >/dev/null
    # --grow: the stock 5.3.0 file system had 4 MiB left once EngineX was in, under what the ext4
    # driver keeps back, so the rootfs grows to a size every 1st-gen partition holds, and the
    # build stops if it ever keeps less than its margin free (az01_packer.py GEN1_ROOTFS_KIB).
    python3 tools/az01-packer/az01_packer.py patch-rootfs "$FW/$base-$BASE-Update.img" \
        ${KEYARG:+--ssh-public-key "$KEYARG"} --overlay "$STAGE" --set-version "$VERSION" --grow --output "$WORK/$base.ext2" >/dev/null
    sh tools/az01-packer/check-hfsplusx.sh "$WORK/$base.ext2"
    python3 tools/az01-packer/az01_packer.py repack "$FW/$base-$BASE-Update.img" \
        --rootfs "$WORK/$base.ext2" --grow --splash "$WORK/$base-splash.bin" --output "$WORK/$base.img" >/dev/null
    rm -f "$WORK/$base.ext2" "$WORK/$base-stock-splash.bin" "$WORK/$base-splash.bin"
    while [ "$#" -ge 2 ]; do
        cmp -s "$FW/$base-$BASE-Update.img" "$FW/$1-$BASE-Update.img" ||
            { echo "$1 is not the same official image as $base" >&2; exit 1; }
        cp "$WORK/$base.img" "$OUT/$1-$VERSION-EngineX-OS-$2$REV-Update.img"
        shift 2
    done
    rm -f "$WORK/$base.img"
}
case $ONLY_GROUP in
    '')
        build SC5000 SC5000 Denon-SC5000-Prime-JP07 SC5000M Denon-SC5000M-Prime-JP08 PRIMEGO Denon-PRIME-GO-JP11 &
        p1=$!
        build SC6000 SC6000 Denon-SC6000-Prime-JP13 SC6000M Denon-SC6000M-Prime-JP14 &
        p2=$!
        build PRIME4 PRIME4 Denon-PRIME-4-JC11 PRIME2 Denon-PRIME-2-JC16 MIXSTREAMPRO Numark-Mixstream-Pro-NH08 &
        p3=$!
        # One wait per job: "wait a b c" only reports c, so set -e would miss a failed group.
        wait "$p1"
        wait "$p2"
        wait "$p3"
        ;;
    SC5000)
        build SC5000 SC5000 Denon-SC5000-Prime-JP07 SC5000M Denon-SC5000M-Prime-JP08 PRIMEGO Denon-PRIME-GO-JP11
        ;;
    SC6000)
        build SC6000 SC6000 Denon-SC6000-Prime-JP13 SC6000M Denon-SC6000M-Prime-JP14
        ;;
    PRIME4)
        build PRIME4 PRIME4 Denon-PRIME-4-JC11 PRIME2 Denon-PRIME-2-JC16 MIXSTREAMPRO Numark-Mixstream-Pro-NH08
        ;;
esac

# 3. Verify every 1st-gen AZ01 image as a container again, then copy 2nd-gen images and record checksums.
mkdir "$OUT/verify"
for f in "$OUT/"*-Update.img; do
    b=$(basename "$f")
    python3 "$ROOT/tools/az01-packer/az01_packer.py" info "$f" > "$OUT/verify/${b%.img}.info.json"
done

if [ -z "$ONLY_GROUP" ]; then
    # #215: legacy *-Data-Bundle.tar.gz artifacts are retired; ship only *-Update.img.
    for m in SCLIVE4 SCLIVE2 PRIME4PLUS PRIMEGOPLUS MIXSTREAMPROPLUS MIXSTREAMPROGO; do
        python3 tools/az01-packer/build-data-bundle.py "$VERSION" --release-tag "$TAG" --prefix "$m" --suite "$WORK/enginex-suite" \
            --hook "$WORK/hooks32/libengine-ui-hook.so" --fsck-hfsplus "$FSCK" --lklfuse "$LKLFUSE_PATH" --require-lklfuse --apfs-fuse "$APFS_FUSE_PATH" --aacenc "$WORK/hooks32/enginex-aacenc" --avdec "$WORK/hooks32/enginex-avdec" --bootvid "$WORK/hooks32/enginex-bootvid" --ui-packs "$WORK/packs.tar.gz" --out "$WORK/bundle-$m" >/dev/null
        cp "$WORK/bundle-$m/$m-$VERSION-EngineX-OS-"*-Update.img "$OUT/"
    done
    for m in PRIME4G2 SYSTEMONE; do
        python3 tools/az01-packer/build-data-bundle.py "$VERSION" --release-tag "$TAG" --prefix "$m" --suite "$WORK/enginex-suite-arm64" \
            --hook "$WORK/hooks64/libengine-ui-hook.so" --fsck-hfsplus "$WORK/hooks64/fsck.hfsplus" --aacenc "$WORK/hooks64/enginex-aacenc" --avdec "$WORK/hooks64/enginex-avdec" --bootvid "$WORK/hooks64/enginex-bootvid" $APFS_SHADOW_ARG --ui-packs "$WORK/packs.tar.gz" --out "$WORK/bundle-$m" >/dev/null
        cp "$WORK/bundle-$m/$m-$VERSION-EngineX-OS-"*-Update.img "$OUT/"
    done
fi

cd "$OUT"
# RELEASE-TAG.txt is the release tag and a newline. A file name proves nothing (and did not say the -rN
# revision before 5.4.0.6), so the signed list names the tag through this file: a deck checks the hash of the
# tag it is offered against it and refuses a genuine older revision shown under a newer tag (#239).
printf '%s\n' "$TAG" > RELEASE-TAG.txt
sha256sum *-Update.img RELEASE-TAG.txt > SHA256SUMS.txt
# Not signed yet: build-installer.sh adds the installers to this list, then sign-release.sh signs it (#239).
ls -l
