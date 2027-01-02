#!/usr/bin/env bash
# End-to-end QEMU-ARM verification gate for Denon DJ PRIME 4+ (JC11S / Engine 5.4.0).
#
# Runs the real armhf PRIME 4+ 5.4.0 /usr/Engine/Engine (Qt 6.7.2) inside an
# isolated unprivileged user+mount+PID namespace against the freshly built
# PRIME4PLUS-*-EngineX-OS-Data-Bundle.tar.gz to guarantee:
#   1. Exhaustive QML compilation across all 4 language packs (zh-Hans, zh-Hant,
#      en, es) + stock AssignmentFiles succeeds with zero regressions vs stock QRC
#      and 100% Component.Ready across critical root/UI views.
#   2. A full unmodified boot (install.sh -> stream-sync -> engine-ui-guard pre/watch/launch
#      -> /usr/Engine/Engine) loads all binary patches/hooks, compiles the entire
#      EmbeddedMain/ControlCenter/SplashScreen QML tree with zero QML load/type/runtime
#      errors, dismisses SplashScreen, and acknowledges boot-ready == boot-token
#      (boot-stage == ui-ready, safe-mode absent).
#   3. Grouped Control Center pages load, accept changes and retain existing mappings in all four languages.
#
# Usage:
#   bash tools/az01-packer/verify-prime4plus-qml-boot.sh \
#       --fw-img /path/to/PRIME4PLUS-5.4.0-Update.img \
#       --bundle /path/to/PRIME4PLUS-5.4.0.1-EngineX-OS-Data-Bundle.tar.gz \
#       [--rootfs /optional/pre-unpacked-rootfs] \
#       [--qrc-dir /optional/pre-extracted-qrc]
set -euo pipefail

OFFICIAL_FW_SHA256="d125ea5742619e908a88421b879622333ca5ee7eaa8f870ffb3376ac9a5c394d"
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)

die() {
    printf 'verify-prime4plus-qml-boot: ERROR: %s\n' "$*" >&2
    exit 1
}

log() {
    printf '==> [prime4plus-qml-boot] %s\n' "$*"
}

FW_IMG=""
BUNDLE=""
ROOTFS_OPT=""
QRC_OPT=""
BOOT_TIMEOUT=240

while [ "$#" -gt 0 ]; do
    case "$1" in
        --fw-img) [ "$#" -ge 2 ] || die "--fw-img requires a path"; FW_IMG=$2; shift 2 ;;
        --bundle) [ "$#" -ge 2 ] || die "--bundle requires a path"; BUNDLE=$2; shift 2 ;;
        --rootfs) [ "$#" -ge 2 ] || die "--rootfs requires a path"; ROOTFS_OPT=$2; shift 2 ;;
        --qrc-dir) [ "$#" -ge 2 ] || die "--qrc-dir requires a path"; QRC_OPT=$2; shift 2 ;;
        --timeout) [ "$#" -ge 2 ] || die "--timeout requires seconds"; BOOT_TIMEOUT=$2; shift 2 ;;
        -h|--help)
            sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'
            exit 0
            ;;
        *) die "unknown argument: $1" ;;
    esac
done

[ -n "$BUNDLE" ] || die "--bundle is required"
[ -f "$BUNDLE" ] || die "bundle not found: $BUNDLE"
BUNDLE=$(cd "$(dirname "$BUNDLE")" && pwd -P)/$(basename "$BUNDLE")

if [ -z "$ROOTFS_OPT" ] && [ -z "$FW_IMG" ]; then
    die "either --fw-img or --rootfs is required"
fi

for cmd in python3 arm-linux-gnueabihf-gcc unshare chroot timeout; do
    command -v "$cmd" >/dev/null 2>&1 || die "missing required tool: $cmd"
done

HOST_ARCH=$(uname -m)
USE_QEMU=0
HAS_BINFMT=0
QEMU_ARM_BIN=""
QEMU_BINFMT_BIN=""
case "$HOST_ARCH" in
    armv7l|armv8l) USE_QEMU=0 ;;
    *)
        USE_QEMU=1
        command -v qemu-arm >/dev/null 2>&1 || die "qemu-arm is required on $HOST_ARCH"
        QEMU_ARM_BIN=$(command -v qemu-arm)
        if [ -f /proc/sys/fs/binfmt_misc/qemu-arm ]; then
            HAS_BINFMT=1
        fi
        if [ -x /usr/libexec/qemu-binfmt/arm-binfmt-P ]; then
            QEMU_BINFMT_BIN=/usr/libexec/qemu-binfmt/arm-binfmt-P
        fi
        ;;
esac

if [ "$(id -u)" -eq 0 ]; then
    UNSHARE_ARGS=(-mnpf --kill-child --mount-proc)
else
    UNSHARE_ARGS=(-Urmnpf --kill-child --mount-proc)
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/enginex-p4p-qml-gate.XXXXXX")
chmod 0755 "$WORK"
cleanup() {
    rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# 1. Prepare unpacked official PRIME 4+ 5.4.0 rootfs.
if [ -n "$ROOTFS_OPT" ]; then
    [ -d "$ROOTFS_OPT" ] || die "--rootfs directory not found: $ROOTFS_OPT"
    [ -x "$ROOTFS_OPT/usr/Engine/Engine" ] || die "missing usr/Engine/Engine in $ROOTFS_OPT"
    STOCK_ROOTFS=$(cd "$ROOTFS_OPT" && pwd -P)
else
    [ -f "$FW_IMG" ] || die "--fw-img not found: $FW_IMG"
    FW_IMG=$(cd "$(dirname "$FW_IMG")" && pwd -P)/$(basename "$FW_IMG")
    command -v debugfs >/dev/null 2>&1 || die "debugfs is required to unpack --fw-img"
    got_sha=$(sha256sum "$FW_IMG" | awk '{print $1}')
    [ "$got_sha" = "$OFFICIAL_FW_SHA256" ] || die "PRIME4PLUS-5.4.0-Update.img SHA-256 mismatch: $got_sha"
    log "Unpacking official PRIME4PLUS-5.4.0 rootfs..."
    python3 -I - "$ROOT/tools/az01-packer" "$FW_IMG" "$WORK/rootfs.ext2" <<'PY'
import hashlib, lzma, shutil, sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import az0x_packer

img_path, out_path = Path(sys.argv[2]), Path(sys.argv[3])
with img_path.open("rb") as f:
    hdr = az0x_packer.parse_header(f.read(az0x_packer.HEADER_SIZE))
    recs = [r for r in hdr["records"] if r["magic"] == "PART" and r["name"] == "rootfs"]
    if len(recs) != 1:
        raise SystemExit(f"expected 1 rootfs record, got {len(recs)}")
    rec = recs[0]
    f.seek(rec["offset"])
    raw = f.read(rec["size"])
    if hashlib.sha256(raw).hexdigest() != rec["sha256"]:
        raise SystemExit("rootfs record SHA-256 mismatch")
    if raw.startswith(b"\xfd7zXZ\x00"):
        with lzma.open(io := __import__("io").BytesIO(raw), "rb") as xf, out_path.open("wb") as out:
            shutil.copyfileobj(xf, out, 1048576)
    else:
        out_path.write_bytes(raw)
PY
    STOCK_ROOTFS="$WORK/stock-rootfs"
    mkdir -p "$STOCK_ROOTFS"
    debugfs -R "rdump / \"$STOCK_ROOTFS\"" "$WORK/rootfs.ext2" >/dev/null 2>&1
    rm -f "$WORK/rootfs.ext2"
    chmod 0755 "$STOCK_ROOTFS"
fi

# 2. Extract stock 5.4.0 QRC if not provided (used as baseline for 100% zero-regression diffing).
if [ -n "$QRC_OPT" ]; then
    [ -d "$QRC_OPT" ] || die "--qrc-dir not found: $QRC_OPT"
    QRC_DIR=$(cd "$QRC_OPT" && pwd -P)
else
    log "Extracting stock 5.4.0 QRC baseline..."
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$WORK/qrc_dump.so" "$ROOT/tools/ui-mod/qrc_dump.c" -ldl
    QRC_DIR="$WORK/qrc"
    python3 -I "$ROOT/tools/ui-mod/extract_qrc.py" --tree "$STOCK_ROOTFS" --preload "$WORK/qrc_dump.so" --out "$QRC_DIR" >/dev/null
    rm -f "$WORK/qrc_dump.so"
fi

# 3. Compile test-only sandbox shim (never shipped): stubs eFuse check in Engine 5.4.0
#    (NT_GNU_BUILD_ID 1e672e735deaef5f96f66a89bd0c22fc7942f47a, 0x3d6df4) and RT schedulers
#    that lack CAP_SYS_NICE inside an unprivileged user namespace.
cat > "$WORK/identity540.c" <<'EOF'
#define _GNU_SOURCE
#include <link.h>
#include <pthread.h>
#include <sched.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

static uintptr_t engine_base;

static int identify_engine540(struct dl_phdr_info *info, size_t size, void *unused) {
    (void)size;
    (void)unused;
    static const unsigned char want_id[20] = {
        0x1e, 0x67, 0x2e, 0x73, 0x5d, 0xea, 0xef, 0x5f, 0x96, 0xf6,
        0x6a, 0x89, 0xbd, 0x0c, 0x22, 0xfc, 0x79, 0x42, 0xf4, 0x7a
    };
    for (unsigned p = 0; p < info->dlpi_phnum; p++) {
        const ElfW(Phdr) *h = info->dlpi_phdr + p;
        if (h->p_type != PT_NOTE) continue;
        const unsigned char *n = (const unsigned char *)(info->dlpi_addr + h->p_vaddr);
        const unsigned char *end = n + h->p_memsz;
        while (n + sizeof(ElfW(Nhdr)) <= end) {
            const ElfW(Nhdr) *note = (const ElfW(Nhdr) *)n;
            size_t names = (note->n_namesz + 3u) & ~3u;
            size_t desc = (note->n_descsz + 3u) & ~3u;
            n += sizeof(*note);
            if (names > (size_t)(end - n) || desc > (size_t)(end - n) - names) break;
            if (note->n_type == NT_GNU_BUILD_ID && note->n_namesz == 4 && note->n_descsz == 20 &&
                memcmp(n, "GNU", 4) == 0 && memcmp(n + names, want_id, 20) == 0) {
                engine_base = info->dlpi_addr;
            }
            n += names + desc;
        }
    }
    return 0;
}

__attribute__((constructor)) static void init_sandbox_shim(void) {
    dl_iterate_phdr(identify_engine540, NULL);
    if (!engine_base) return;
    const uint32_t ok_stub[2] = {0xe3a00001u, 0xe12fff1eu}; /* mov r0, #1; bx lr */
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    void *at = (void *)(engine_base + 0x3d6df4u);
    void *start = (void *)((uintptr_t)at & ~(page - 1u));
    if (mprotect(start, page, PROT_READ | PROT_WRITE) != 0) _exit(127);
    memcpy(at, ok_stub, sizeof(ok_stub));
    if (mprotect(start, page, PROT_READ | PROT_EXEC) != 0) _exit(127);
    __builtin___clear_cache((char *)at, (char *)at + sizeof(ok_stub));
}

int sched_setscheduler(pid_t pid, int policy, const struct sched_param *param) {
    (void)pid; (void)policy; (void)param;
    return 0;
}

int pthread_setschedparam(pthread_t thread, int policy, const struct sched_param *param) {
    (void)thread; (void)policy; (void)param;
    return 0;
}
EOF
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC \
    -o "$WORK/identity540.so" "$WORK/identity540.c"

# 4. Unpack and install the Data Bundle via its own install.sh into $WORK/installed-data.
log "Installing Data Bundle via bundle install.sh..."
mkdir -p "$WORK/bundle-extract" "$WORK/installed-data/enginex" "$WORK/installed-data/alsa"
tar -xzf "$BUNDLE" -C "$WORK/bundle-extract"
BUNDLE_TOP=$(find "$WORK/bundle-extract" -mindepth 1 -maxdepth 1 -type d -name '*EngineX-OS-Data-Bundle*' | head -n 1)
[ -n "$BUNDLE_TOP" ] || die "no EngineX-OS-Data-Bundle directory inside $BUNDLE"
ENGINEX_CUSTOM="$WORK/installed-data/enginex" \
ENGINEX_ALSA_DIR="$WORK/installed-data/alsa" \
    sh "$BUNDLE_TOP/install.sh" >/dev/null
[ -x "$WORK/installed-data/enginex/bundle/bin/enginex-suite" ] || die "install.sh did not install enginex-suite"
[ -f "$WORK/installed-data/enginex/bundle/lib/libengine-ui-hook.so" ] || die "install.sh did not install libengine-ui-hook.so"
[ -d "$WORK/installed-data/enginex/ui/packs/zh-Hans" ] || die "install.sh did not unpack zh-Hans UI pack"

# The Update.img payload was compared byte for byte to this bundle by build-prime4plus.sh.
# Reconstruct the shipped pages (three languages normally use deltas) before sandbox overlays.
# A damaged delta can otherwise look like a working page via the English fallback.
python3 -I -B - "$ROOT/tools/ui-mod" "$BUNDLE_TOP/ui-packs.tar" <<'PY'
import re, sys
sys.path.insert(0, sys.argv[1])
from pack_delta import read_archive

files = read_archive(sys.argv[2])
# Check the reconstructed pages, not just the base language: delta packs
# must not reintroduce a reference to removed artwork.
for name, page in files.items():
    if not name.endswith(".qml"):
        continue
    if b"icons/splash/" in page.replace(b"icons/splash/bootvid.frag.qsb", b""):
        raise SystemExit(f"{name}: removed splash asset still referenced")
    if name.endswith("/Items/SplashScreen.qml") and any(
        x in page for x in (b"scBootAnimLandscape", b"scBootAnimPortrait", b"field_canvas", b"finale_bg", b"end_still")
    ):
        raise SystemExit(f"{name}: legacy field animation in UI pack")
tabs = "Skins/Embedded/Views/ControlCenter/Tabs/"
required = {
    "Preferences/PlaybackTabContent.qml": (
        "EngineX_RollMode", "EngineX_VocalRadar", "EngineX_RadarPreview",
        "EngineX_PerformanceKey", "EngineX_PerformanceFX", "EngineX_PerformancePair", "EngineX_PerformanceMemory",
    ),
    "LayoutManagerTab.qml": ("EngineX_PerformanceSlot", "EngineX_PerformanceJob", "EngineX_PerformanceAssign"),
}
for lang in ("en", "zh-Hans", "zh-Hant", "es"):
    splash = files[f"packs/{lang}/Skins/Embedded/Items/SplashScreen.qml"]
    if b"scBootAnim.filmRuns ? scBootAnimRunning : null" not in splash or b"splashCustomScene" not in splash:
        raise SystemExit(f"{lang}: PRIME 4+ film or custom handoff missing")
    driver = f"packs/{lang}/Skins/Common/Items/QmlWarnings.qml"
    if driver in files:
        raise SystemExit(f"Refusing to shadow a shipped file with the test driver: {driver}")
    for page, controls in required.items():
        path = f"packs/{lang}/{tabs}{page}"
        if path not in files:
            raise SystemExit(f"Missing {path} in UI archive")
        names = re.findall(r'\bobjectName\s*:\s*"([^"]+)"', files[path].decode("utf-8"))
        if {"EngineX_PerformanceTools", "EngineX_PerformanceSection"}.intersection(names):
            raise SystemExit(f"{path}: obsolete extra Performance tools menu")
        for name in controls:
            if names.count(name) != 1:
                raise SystemExit(f"{path}: expected one {name}, found {names.count(name)}")
    print(f"    {lang}: direct Roll, radar and custom pads controls present in bundle")
PY

# Helper to mount chroot sandbox inside unshare -Urmnpf.
write_sandbox_prelude() {
    cat <<'PRELUDE'
setup_sandbox_mounts() {
    local w=$1 stock_rootfs=$2 use_qemu=$3 qemu_arm=$4 qemu_binfmt=$5
    local REPO=$6
    local r="$w/root"
    ip link set lo up 2>/dev/null || true
    mount --bind "$stock_rootfs" "$r"
    for d in tmp run data sys; do
        mkdir -p "$r/$d"
        mount -t tmpfs tmpfs "$r/$d"
    done
    mount --bind "$w/data" "$r/data"
    mkdir -p "$r/dev"
    mount --rbind /dev "$r/dev"
    if [ "$use_qemu" = "1" ]; then
        mkdir -p "$r/usr/bin"
        if [ ! -e "$r/usr/bin/qemu-arm" ]; then
            touch "$r/usr/bin/qemu-arm" 2>/dev/null || true
        fi
        if [ -e "$r/usr/bin/qemu-arm" ]; then
            mount --bind "$qemu_arm" "$r/usr/bin/qemu-arm"
        fi
        if [ -n "$qemu_binfmt" ] && [ -x "$qemu_binfmt" ]; then
            mkdir -p "$r/usr/libexec/qemu-binfmt"
            touch "$r/usr/libexec/qemu-binfmt/arm-binfmt-P"
            mount --bind "$qemu_binfmt" "$r/usr/libexec/qemu-binfmt/arm-binfmt-P"
        fi
        for hlib in /lib64 /lib/x86_64-linux-gnu /usr/lib/x86_64-linux-gnu; do
            if [ -d "$hlib" ]; then
                mkdir -p "$r$hlib"
                mount --bind -o ro "$hlib" "$r$hlib"
            fi
        done
    fi
    mkdir -p "$r/var/volatile/tmp" "$r/var/volatile/log" "$r/var/volatile/cache" \
             "$r/run/dbus" "$r/tmp/enginex-engine-home"
    mount -t tmpfs tmpfs "$r/var/lib"
    mkdir -p "$r/var/lib/dbus"
    printf '1234567890abcdef1234567890abcdef\n' > "$r/var/lib/dbus/machine-id"
    cat > "$r/tmp/dbus-sbx.conf" <<'DBUS'
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-BUS Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>system</type><listen>unix:path=/run/dbus/system_bus_socket</listen><auth>EXTERNAL</auth><policy context="default"><allow send_destination="*"/><allow own="*"/><allow receive_type="*"/></policy></busconfig>
DBUS
    mkdir -p "$r/sys/firmware/devicetree/base" "$r/sys/devices/system/cpu"
    for f in online possible present; do
        printf '0-3\n' > "$r/sys/devices/system/cpu/$f"
    done
    printf 'JC11S\0' > "$r/sys/firmware/devicetree/base/inmusic,product-code"
    printf 'inmusic,jc11s\0inmusic,az01\0rockchip,rk3288\0' > "$r/sys/firmware/devicetree/base/compatible"
    mount --bind /proc "$r/proc"
    printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$w/interrupts"
    mount --bind "$w/interrupts" "$r/proc/interrupts"
    mount -t tmpfs tmpfs "$r/proc/irq"
    mkdir -p "$r/proc/irq/41"
    printf 'f\n' > "$r/proc/irq/41/smp_affinity"
    printf '0-3\n' > "$r/proc/irq/41/smp_affinity_list"
    . "$REPO/tools/az01-packer/deck-root.sh"
    R="$r"
    deck_root_readonly "$R"
}
PRELUDE
}

# ==============================================================================
# PHASE 1: Exhaustive 4-language QML compile check vs stock 5.4.0 QRC baseline
# ==============================================================================
log "Phase 1/3: Compiling all pack QML files across zh-Hans, zh-Hant, en, es in real Engine 5.4.0 (Qt 6.7.2)..."

run_qml_compile_pass() {
    local mode=$1 lang=$2 out_file=$3
    local sbx="$WORK/cqc-$mode-$lang"
    rm -rf "$sbx"
    mkdir -p "$sbx/root" "$sbx/data/enginex"
    cp -a "$WORK/installed-data/enginex/bundle" "$sbx/data/enginex/bundle"
    cp "$WORK/identity540.so" "$sbx/data/enginex/identity540.so"
    mkdir -p "$sbx/data/enginex/ui/packs/$lang/Skins/Embedded"
    if [ "$mode" = "pack" ]; then
        rm -rf "$sbx/data/enginex/ui"
        cp -a "$WORK/installed-data/enginex/ui" "$sbx/data/enginex/ui"
    fi
    printf 'lang=%s\nperformance_mode=standard\n' "$lang" > "$sbx/data/enginex/ui/settings.conf"

    # A delta pack contains only from-en.delta and language-only files.
    # Cover the effective QML tree, including every inherited English page.
    # Stock sees the union so it can establish the same baseline for all.
    local packs="$WORK/installed-data/enginex/ui/packs"
    local -a languages=("$lang")
    if [ "$mode" = "stock" ]; then
        languages=(en zh-Hans zh-Hant es)
    elif [ -f "$packs/$lang/from-en.delta" ]; then
        languages+=(en)
    fi
    local part
    for part in "${languages[@]}"; do
        (cd "$packs/$part" && find . -type f -name '*.qml' | sed 's|^\./|qrc:/|')
    done | LC_ALL=C sort -u > "$sbx/urls.txt"
    if [ "$lang" = "zh-Hans" ]; then
        (
            cd "$STOCK_ROOTFS"
            find usr/Engine/AssignmentFiles -name '*.qml' | sed 's|^|file:///|' | LC_ALL=C sort
        ) >> "$sbx/urls.txt"
    fi

    # The runtime resolves a delta's English main.qml before any loose file
    # in the language directory. Only override the entry point, via the
    # higher-priority mod overlay in this disposable compile sandbox. Do not
    # touch the signed pack or the separate, unmodified boot sandbox.
    local probe="$sbx/data/enginex/ui/mods-overlay/Skins/Embedded/main.qml"
    mkdir -p "$(dirname "$probe")"
    python3 -I - "$ROOT/tools/az01-packer/controller-qml-compile-probe.qml" "$probe" "JC11S-$mode-$lang" "$sbx/urls.txt" "$out_file.urls" <<'PY'
import json, sys
src, out, board, urls_path, filtered_out = sys.argv[1:]
urls = [u for u in open(urls_path, encoding="utf-8").read().splitlines() if u != "qrc:/Skins/Embedded/main.qml"]
open(filtered_out, "w", encoding="utf-8").write("\n".join(urls) + "\n")
text = open(src, encoding="utf-8").read()
text = text.replace("@BOARD@", board).replace("@URLS@", json.dumps(urls))
open(out, "w", encoding="utf-8").write(text)
PY

    run_qml_engine "$mode" "$lang" "$sbx"
    cp "$sbx/engine.log" "$out_file"
    rm -rf "$sbx"
}

run_qml_engine() {
    local mode=$1 lang=$2 sbx=$3 limit=180 pass=${4:-initial}
    local runner=""
    if [ "$USE_QEMU" = "1" ] && [ "$HAS_BINFMT" = "0" ]; then
        runner="/usr/bin/qemu-arm"
    fi

    unshare "${UNSHARE_ARGS[@]}" bash -s -- \
        "$sbx" "$STOCK_ROOTFS" "$USE_QEMU" "$QEMU_ARM_BIN" "$QEMU_BINFMT_BIN" "$runner" "$ROOT" <<INNER
set -euo pipefail
$(write_sandbox_prelude)
SBX=\$1; STOCK=\$2; UQ=\$3; QA=\$4; QB=\$5; RUNNER=\$6; DECKREPO=\$7
setup_sandbox_mounts "\$SBX" "\$STOCK" "\$UQ" "\$QA" "\$QB" "\$DECKREPO"
R="\$SBX/root"
chroot "\$R" \${RUNNER:+\$RUNNER} /usr/bin/dbus-daemon --config-file=/tmp/dbus-sbx.conf --fork --nopidfile > "\$SBX/dbus.log" 2>&1 || true
if [ "$mode" = performance ]; then
    chroot "\$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin GOMEMLIMIT=48MiB GOGC=50 \
        \${RUNNER:+\$RUNNER} /data/enginex/bundle/bin/stream-sync --listen :8080 > "\$SBX/stream-sync.log" 2>&1 &
    SS_PID=\$!
fi
rc=0
engine=(chroot "\$R" /usr/bin/env -i \
    PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    HOME=/tmp/enginex-engine-home \
    LD_LIBRARY_PATH=/usr/qt/lib \
    LD_PRELOAD=/data/enginex/identity540.so:/data/enginex/bundle/lib/libengine-ui-hook.so \
    QT_QPA_PLATFORM=offscreen \
    QML_DISABLE_DISK_CACHE=1 \
    MALLOC_ARENA_MAX=1 \
    QML_IMPORT_PATH=":/Skins::/airAssignments::/ControlSurfaceModules" \
    \${RUNNER:+\$RUNNER} /usr/Engine/Engine -d0 -loggerOptions "Type, Message, Thread, Category, SplitLongLines")
if [ "$mode" = performance ]; then
    # End this disposable player after its last assertion, as in the boot
    # gate. A watchdog expiry or an early crash is not a successful run.
    # Truncate synchronously. The reload uses the same sandbox; otherwise
    # grep can read the previous PASS before the background redirect runs.
    : > "\$SBX/engine.log"
    "\${engine[@]}" > "\$SBX/engine.log" 2>&1 &
    player_pid=\$!
    rc=124
    for elapsed in \$(seq 1 "$limit"); do
        if ! kill -0 "\$player_pid" 2>/dev/null; then
            rc=0
            wait "\$player_pid" || rc=\$?
            break
        fi
        if grep -aFq 'P4PERF PASS|$lang|' "\$SBX/engine.log"; then
            # Let pending layout diagnostics and asynchronous writes settle.
            sleep 1
            if kill -0 "\$player_pid" 2>/dev/null; then rc=0; fi
            break
        fi
        if grep -aFq 'P4PERF FAIL|' "\$SBX/engine.log"; then rc=1; break; fi
        sleep 1
    done
    kill "\$player_pid" 2>/dev/null || true
    kill "\$SS_PID" 2>/dev/null || true
    printf '    Control Center ($lang/$pass), probe rc=%s, elapsed=%ss\n' "\$rc" "\$elapsed"
    grep -aF 'P4PERF ' "\$SBX/engine.log" || true
    if [ "$pass" = reload ]; then
        marks=(RELOAD)
    else
        marks=(ROLL RADAR ASSIGN)
        if [ "$lang" = en ]; then marks+=(SYNTHETIC); fi
        for page in Playback Layout Library Device Mixer Services About; do
            grep -aFq "P4PERF PAGE|$lang|\$page|" "\$SBX/engine.log" || rc=1
        done
    fi
    for mark in START "\${marks[@]}" PASS; do
        grep -aFq "P4PERF \$mark|$lang|" "\$SBX/engine.log" || rc=1
    done
    if [ "\$rc" != 0 ] || \
       grep -aEq 'P4PERF (ERROR|FAIL)|ReferenceError|TypeError|Syntax error|Component is not ready|Cannot assign to non-existent|possible QQuickItem::polish|called polish\(\) inside updatePolish|(TabContent|LayoutManagerTab|QmlWarnings)\.qml.*Binding loop detected' "\$SBX/engine.log"; then
        echo "Control Center verification failed for $lang/$pass:" >&2
        grep -aE 'TabContent.qml|LayoutManagerTab.qml|QmlWarnings.qml|ReferenceError|TypeError|Syntax error|Component is not ready|Cannot assign to non-existent|engine-ui-hook: (pack|.*delta)' "\$SBX/engine.log" | tail -n 40 >&2 || true
        tail -n 30 "\$SBX/engine.log" >&2
        grep -aE '^(Stream Sync:|[^ ]+ [^ ]+ (stream-sync:|mods:))' "\$SBX/stream-sync.log" | tail -n 10 >&2 || true
        exit 1
    fi
    exit 0
fi
timeout --kill-after=5s "${limit}s" "\${engine[@]}" > "\$SBX/engine.log" 2>&1 || rc=\$?
if ! grep -aq "CQC DONE|JC11S-$mode-$lang|" "\$SBX/engine.log"; then
    echo "CQC probe did not complete for $mode/$lang (rc=\$rc):" >&2
    grep -aE 'CQC |ReferenceError|TypeError|Syntax error|Component is not ready|engine-ui-hook: (pack|.*delta)' "\$SBX/engine.log" | tail -n 20 >&2 || true
    tail -n 60 "\$SBX/engine.log" >&2
    exit 1
fi
INNER
}

run_qml_compile_pass stock zh-Hans "$WORK/cqc-stock.log"
for lang in zh-Hans zh-Hant en es; do
    run_qml_compile_pass pack "$lang" "$WORK/cqc-pack-$lang.log"
done

python3 -I - "$WORK" <<'PY'
import re, sys
from pathlib import Path

work = Path(sys.argv[1])
done_re = re.compile(r"CQC DONE\|([^|]+)\|ok (\d+)\|failed (\d+)\|")
fail_re = re.compile(r"CQC FAIL\|([^|]+)\|(\d+)\|")
err_re = re.compile(r"CQC ERR\|([^|]+)\|(\d+)\|([^\r\n\[]+)")

def parse_log(path: Path):
    txt = path.read_text(encoding="utf-8", errors="replace")
    urls = Path(str(path) + ".urls").read_text(encoding="utf-8").splitlines()
    dm = done_re.search(txt)
    if not dm:
        raise SystemExit(f"missing CQC DONE in {path}")
    ok_cnt, bad_cnt = int(dm.group(2)), int(dm.group(3))
    total = ok_cnt + bad_cnt
    if not urls or total != len(urls):
        raise SystemExit(f"incomplete CQC in {path}: {total} results for {len(urls)} URLs")
    fails = set()
    for m in fail_re.finditer(txt):
        idx = int(m.group(2)) - 1
        if 0 <= idx < len(urls):
            fails.add(urls[idx])
    errs = {}
    for m in err_re.finditer(txt):
        idx = int(m.group(2)) - 1
        if 0 <= idx < len(urls):
            errs.setdefault(urls[idx], []).append(m.group(3).strip())
    if len(fails) != bad_cnt:
        raise SystemExit(f"incomplete CQC diagnostics in {path}: {len(fails)} of {bad_cnt} failures")
    return total, bad_cnt, fails, errs

s_total, s_bad, stock_fails, _ = parse_log(work / "cqc-stock.log")
print(f"    stock baseline: {s_total - len(stock_fails)}/{s_total} standalone Ready ({len(stock_fails)} stock context-dependent files)")

CRITICAL_READY = (
    "qrc:/Skins/Embedded/EmbeddedMain.qml",
    "qrc:/Skins/Embedded/Views/EmbeddedView.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/ControlCenter.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/ControlCenterTab.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/PreferencesTabView.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Base/FlickableTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/PlaybackTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/AboutTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/LibraryTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/MixerTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/ServicesTabContent.qml",
    "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/LayoutManagerTab.qml",
    "qrc:/Skins/Embedded/Items/SplashScreen.qml",
    "qrc:/Skins/Embedded/Items/Keyboard.qml",
)

regressions = []
for lang in ("zh-Hans", "zh-Hant", "en", "es"):
    total, bad, fails, errs = parse_log(work / f"cqc-pack-{lang}.log")
    new_fails = sorted(fails - stock_fails)
    tested = set((work / f"cqc-pack-{lang}.log.urls").read_text(encoding="utf-8").splitlines())
    missing_crit = [u for u in CRITICAL_READY if u in fails or u not in tested]
    print(f"    pack {lang:7s}: {total - len(fails)}/{total} Ready, regressions_vs_stock={len(new_fails)}")
    for u in sorted(set(new_fails) | set(missing_crit)):
        detail = "; ".join(errs.get(u, ["failed to compile"]))
        regressions.append(f"[{lang}] {u}: {detail}")

if regressions:
    raise SystemExit("QML compile failures detected in real PRIME 4+ Engine 5.4.0:\n  " + "\n  ".join(regressions))
PY

# ==============================================================================
# PHASE 2: Full unmodified PRIME 4+ boot + SplashScreen unlock + boot-ready gate
# ==============================================================================
log "Phase 2/3: Booting unmodified PRIME 4+ Data Bundle through stream-sync + engine-ui-guard + /usr/Engine/Engine..."

BOOT_SBX="$WORK/boot-sbx"
mkdir -p "$BOOT_SBX/root" "$BOOT_SBX/data"
cp -a "$WORK/installed-data/enginex" "$BOOT_SBX/data/enginex"
cp "$WORK/identity540.so" "$BOOT_SBX/data/enginex/identity540.so"
printf 'lang=zh-Hans\nui_theme=cyber-booth\n' > "$BOOT_SBX/data/enginex/ui/settings.conf"

RUNNER_OPT=""
if [ "$USE_QEMU" = "1" ] && [ "$HAS_BINFMT" = "0" ]; then
    RUNNER_OPT="/usr/bin/qemu-arm"
fi

unshare "${UNSHARE_ARGS[@]}" bash -s -- \
    "$BOOT_SBX" "$STOCK_ROOTFS" "$USE_QEMU" "$QEMU_ARM_BIN" "$QEMU_BINFMT_BIN" "$RUNNER_OPT" "$BOOT_TIMEOUT" "$ROOT" <<INNER
set -euo pipefail
$(write_sandbox_prelude)
SBX=\$1; STOCK=\$2; UQ=\$3; QA=\$4; QB=\$5; RUNNER=\$6; LIMIT=\$7; DECKREPO=\$8
setup_sandbox_mounts "\$SBX" "\$STOCK" "\$UQ" "\$QA" "\$QB" "\$DECKREPO"
R="\$SBX/root"

chroot "\$R" \${RUNNER:+\$RUNNER} /usr/bin/dbus-daemon --config-file=/tmp/dbus-sbx.conf --fork --nopidfile > "\$SBX/dbus.log" 2>&1 || true

chroot "\$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin GOMEMLIMIT=48MiB GOGC=50 \
    \${RUNNER:+\$RUNNER} /data/enginex/bundle/bin/stream-sync --listen :8080 > "\$SBX/stream-sync.log" 2>&1 &
SS_PID=\$!

chroot "\$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    ENGINEX_ENGINE_GUARDIAN=/data/enginex/bundle/bin/engine-guardian \
    ENGINEX_RB_BRIDGE=/data/enginex/bundle/bin/rb-bridge \
    ENGINEX_STREAM_SYNC=/data/enginex/bundle/bin/stream-sync \
    ENGINEX_PERF_TUNE=/data/enginex/bundle/bin/enginex-perf-tune \
    /data/enginex/bundle/bin/engine-ui-guard pre > "\$SBX/guard-pre.log" 2>&1

chroot "\$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    ENGINEX_BOOT_TIMEOUT="\$LIMIT" \
    ENGINEX_ENGINE_GUARDIAN=/data/enginex/bundle/bin/engine-guardian \
    ENGINEX_PERF_TUNE=/data/enginex/bundle/bin/enginex-perf-tune \
    /data/enginex/bundle/bin/engine-ui-guard watch > "\$SBX/guard-watch.log" 2>&1 &
GW_PID=\$!

chroot "\$R" /usr/bin/env -i \
    PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    HOME=/tmp/enginex-engine-home \
    LD_LIBRARY_PATH=/usr/qt/lib \
    ENGINEX_UI_HOOK=/data/enginex/identity540.so:/data/enginex/bundle/lib/libengine-ui-hook.so \
    ENGINEX_STREAM_SYNC=/data/enginex/bundle/bin/stream-sync \
    QT_QPA_PLATFORM=offscreen \
    QML_DISABLE_DISK_CACHE=1 \
    MALLOC_ARENA_MAX=1 \
    /data/enginex/bundle/bin/engine-ui-guard launch /usr/Engine/Engine -d0 -loggerOptions "Type, Message, Thread, Category, SplitLongLines" \
    > "\$SBX/engine.log" 2>&1 &
ENG_PID=\$!

ready_ok=0
for elapsed in \$(seq 1 "\$LIMIT"); do
    if ! kill -0 "\$ENG_PID" 2>/dev/null; then
        echo "Engine exited prematurely at \${elapsed}s!" >&2
        break
    fi
    if [ -s "\$SBX/data/enginex/ui/boot-ready" ] && \
       cmp -s "\$SBX/data/enginex/ui/boot-token" "\$SBX/data/enginex/ui/boot-ready" && \
       [ "\$(cat "\$SBX/data/enginex/ui/boot-stage" 2>/dev/null || true)" = "ui-ready" ]; then
        echo "    boot-ready acknowledged in \${elapsed}s (boot-stage=ui-ready)"
        ready_ok=1
        break
    fi
    sleep 1
done

kill "\$ENG_PID" "\$GW_PID" "\$SS_PID" 2>/dev/null || true
wait 2>/dev/null || true
if [ "\$ready_ok" != "1" ]; then
    echo "Engine did not signal readiness. Last boot diagnostics:" >&2
    for log_file in engine.log guard-pre.log guard-watch.log; do
        tail -n 40 "\$SBX/\$log_file" >&2 || true
    done
    exit 1
fi
INNER

ELOG="$BOOT_SBX/engine.log"
UI_DIR="$BOOT_SBX/data/enginex/ui"

[ ! -e "$UI_DIR/safe-mode" ] || die "safe-mode marker was triggered during boot"
[ -s "$UI_DIR/boot-token" ] || die "boot-token missing"
cmp -s "$UI_DIR/boot-token" "$UI_DIR/boot-ready" || die "boot-ready does not match boot-token"
[ "$(cat "$UI_DIR/boot-stage")" = "ui-ready" ] || die "expected boot-stage=ui-ready, got $(cat "$UI_DIR/boot-stage" 2>/dev/null || echo missing)"

grep -aq "engine-ui-hook: Engine 5.4.0-sclive4" "$ELOG" || die "hook did not match Engine 5.4.0-sclive4"
applied_count=$(grep -ac "engine-ui-hook: applied 0x" "$ELOG" || true)
[ "$applied_count" -ge 30 ] || die "expected >=30 applied binary patches, got $applied_count"
grep -aq "engine-ui-hook: 21 DSP guards/transitions installed" "$ELOG" || die "missing 21 DSP guards"
grep -aq "engine-ui-hook: PX product=JC11S installed" "$ELOG" || die "missing PX product=JC11S"
grep -aq "engine-ui-hook: Color FX channel knobs installed" "$ELOG" || die "missing Color FX channel knobs hook"

if bad_qml=$(grep -aE 'Type [A-Za-z_][A-Za-z0-9_]* unavailable|Invalid property assignment|PropertyChanges does not support|is not a type|is not installed|Cannot assign to non-existent|Expected token|Syntax error|ReferenceError|TypeError|QQmlComponent: Component is not ready|failed to load component|possible QQuickItem::polish|called polish\(\) inside updatePolish|Crash with|Unknown exit code' "$ELOG"); then
    printf 'Fatal QML/Engine error(s) detected during PRIME 4+ boot:\n%s\n' "$bad_qml" >&2
    exit 1
fi

# Keep the boot gate above completely unmodified. These fresh instances run only
# the installed Engine + stream-sync, with the same offscreen renderer as CQC.
# stream-sync starts modsResume in parallel with Engine. With no enabled
# Mods, pkg/mods.StartEnabled removes mods-overlay: a driver placed there
# can vanish before Qt reads it. Use a new file in the disposable language
# pack instead. The archive check above ensures this is a stock-only path;
# no shipped page, row or EmbeddedMain is replaced. Phase 1 has no service.
log "Phase 3/3: Opening grouped Playback, Layout and settings in all installed languages..."
# Keep shots even on a failed assertion, to make geometry regressions diagnosable.
copy_previews() {
    local dir=$1 lang=$2 out="${GITHUB_WORKSPACE:-$ROOT}/performance-preview"
    local shot suffix
    mkdir -p "$out"
    for shot in "$dir"/data/performance-preview-*.png; do
        [ -s "$shot" ] || continue
        suffix=${shot##*/performance-preview-}
        cp "$shot" "$out/$lang-$suffix"
    done
}
for lang in zh-Hans zh-Hant en es; do
    sbx="$WORK/performance-$lang"
    mkdir -p "$sbx/root" "$sbx/data"
    cp -a "$WORK/installed-data/enginex" "$sbx/data/enginex"
    cp "$WORK/identity540.so" "$sbx/data/enginex/identity540.so"
    settings="$sbx/data/enginex/ui/settings.conf"
    printf 'lang=%s\nperformance_mode=standard\n' "$lang" > "$settings"
    probe="$sbx/data/enginex/ui/packs/$lang/Skins/Common/Items/QmlWarnings.qml"
    [ ! -e "$probe" ] || die "Performance: test driver would overwrite an installed file ($lang)"
    mkdir -p "$(dirname "$probe")"
    sed "s/@LANG@/$lang/g; s/@RELOAD@/false/g" "$SCRIPT_DIR/prime4plus-performance-probe.qml" > "$probe"
    if ! run_qml_engine performance "$lang" "$sbx"; then
        copy_previews "$sbx" "$lang"
        die "Control Center exercise failed ($lang)"
    fi
    copy_previews "$sbx" "$lang"
    [ -s "$probe" ] || die "Performance: sandbox driver disappeared ($lang)"
    for suffix in Playback-0 Roll Key FX Radar Memory Layout-0 Pads Assign; do
        [ -s "$sbx/data/performance-preview-$suffix.png" ] || die "Missing preview: $lang-$suffix"
    done
    grep -Fxq 'roll_shift_layer=1' "$settings" || die "Performance: Shift + ROLL not saved ($lang)"
    grep -Fxq 'vocal_radar=1' "$settings" || die "Performance: vocal radar not saved ($lang)"
    grep -Fxq 'pad_mode_slots=Default,Default,Default,CUSTOM' "$settings" || die "Performance: mode button 4 not saved ($lang)"
    bank='CUE1,LOOP_4,STEM_DRUMS,STEM_VOCAL,CUE2,ROLL_1/2,JUMP_BACK,JUMP_FWD'
    grep -Fxq "custom_pads=AUTO_BUILD_UP_8,${bank#*,},$bank" "$settings" || die "Performance: first pad or other mappings differ ($lang)"
    log "Verified $lang: Shift + ROLL, radar, persisted slot 4 and pad 1; all other slots and 15 pads retained"
    if [ "$lang" = en ]; then
        # A new Engine and service must restore the choices from the same
        # /data. The second probe reads only; it sends no settings writes.
        # The hook indexes all files (including the sandbox-only driver)
        # by .pack-id, not per-file mtime. Replacing only that file can run
        # the initial driver again from the index. Retain the first index
        # outside the test pack; never touch settings or the shipped pack.
        cached="$sbx/data/enginex/ui/packs/$lang/.pack.bin"
        if [ -f "$cached" ]; then
            if LC_ALL=C grep -aFq 'readonly property bool reload: "false"' "$cached"; then
                log "Sandbox cache contains the initial driver; reindex for the read-only reload"
            fi
            mv "$cached" "$sbx/first-driver.pack.bin"
        fi
        sed "s/@LANG@/$lang/g; s/@RELOAD@/true/g" "$SCRIPT_DIR/prime4plus-performance-probe.qml" > "$sbx/reload.qml"
        mv "$sbx/reload.qml" "$probe"
        if ! run_qml_engine performance "$lang" "$sbx" reload; then
            copy_previews "$sbx" "$lang"
            die "Control Center reload failed ($lang)"
        fi
        for keep in 'roll_shift_layer=1' 'vocal_radar=1' 'pad_mode_slots=Default,Default,Default,CUSTOM' \
                    "custom_pads=AUTO_BUILD_UP_8,${bank#*,},$bank"; do
            grep -Fxq "$keep" "$settings" || die "Performance: changed during reload (${keep%%=*})"
        done
    fi
    rm -rf "$sbx"
done

log "PASS: All 4 UI packs compile and open grouped controls; PRIME 4+ Engine 5.4.0 reached ui-ready with 0 QML errors."
