#!/bin/sh
# Safe SSH deploy + live verification + instant rollback for Denon Prime 4 (armv7l armhf).
#
# Usage:
#   sh tools/enginex-rmxd/deploy_ssh.sh test root@<PRIME4_IP>
#   sh tools/enginex-rmxd/deploy_ssh.sh status root@<PRIME4_IP>
#   sh tools/enginex-rmxd/deploy_ssh.sh rollback root@<PRIME4_IP>
#   sh tools/enginex-rmxd/deploy_ssh.sh permanent root@<PRIME4_IP>
#   sh tools/enginex-rmxd/deploy_ssh.sh stage-only   # builds bundle into /tmp without SSH
set -eu

CMD=${1:-}
TARGET=${2:-}
DIR=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$DIR/../.." && pwd)
STAGE=/tmp/prime4-rmx-stage
TAR=/tmp/prime4-rmx-bundle.tar.gz

build_armhf_artifacts() {
    echo "==> Checking hook features and mods manifest..."
    python3 "$REPO/tools/ui-mod/check_hook_features.py" --target-arch armhf
    sh "$DIR/build.sh"

    rm -rf "$STAGE"
    mkdir -p "$STAGE/rmx-lpd8/bin"
    cp "$REPO/docs/mods/src/rmx-lpd8/mod.json" \
       "$REPO/docs/mods/src/rmx-lpd8/start.sh" \
       "$REPO/docs/mods/src/rmx-lpd8/Panel.qml" \
       "$REPO/docs/mods/src/rmx-lpd8/README.md" \
       "$STAGE/rmx-lpd8/"
    cp "$REPO/docs/mods/src/rmx-lpd8/bin/enginex-rmxd-armhf" "$STAGE/rmx-lpd8/bin/"
    chmod 0755 "$STAGE/rmx-lpd8/start.sh" "$STAGE/rmx-lpd8/bin/enginex-rmxd-armhf"

    echo "==> Building armhf libengine-ui-hook.so..."
    if command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1; then
        OUT="$STAGE/libengine-ui-hook.so" "$REPO/tools/ui-mod/build.sh"
    elif command -v zig >/dev/null 2>&1; then
        # Denon Prime 4 runs armv7l hard-float NEON; glibc <= 2.38 matching shipped hook.
        # Link against Prime 4's libgcc_s.so.1 so C++ exceptions from Engine unwind cleanly
        # across wrapped hook functions (__aeabi_unwind_cpp_pr0@GCC_3.5 instead of compiler-rt stub).
        LIBGCC_OPT=""
        if [ -f /tmp/prime4-libs/libgcc_s.so.1 ]; then
            LIBGCC_OPT="/tmp/prime4-libs/libgcc_s.so.1"
        elif [ -n "${TARGET:-}" ]; then
            mkdir -p /tmp/prime4-libs
            if ssh -o BatchMode=yes "$TARGET" 'cat /lib/libgcc_s.so.1' > /tmp/prime4-libs/libgcc_s.so.1 2>/dev/null; then
                LIBGCC_OPT="/tmp/prime4-libs/libgcc_s.so.1"
            fi
        fi
        if [ -z "$LIBGCC_OPT" ]; then
            echo "Warning: /tmp/prime4-libs/libgcc_s.so.1 missing; pass TARGET (e.g. test root@ip) so C++ unwind binds libgcc_s.so.1!" >&2
        fi
        zig cc -target arm-linux-gnueabihf.2.34 -mcpu=cortex_a9 -mfpu=neon -mfloat-abi=hard \
            -O2 -Wall -Wextra -Werror=missing-field-initializers -shared -fPIC \
            -funwind-tables -fasynchronous-unwind-tables \
            -U_FORTIFY_SOURCE -D_FORTIFY_SOURCE=0 -ffunction-sections -fdata-sections \
            -Wl,--gc-sections -Wl,-z,now -Wl,-z,defs -Wl,-z,notext -Wl,-z,max-page-size=4096 \
            -o "$STAGE/libengine-ui-hook.so" "$REPO/tools/ui-mod/engine_ui_hook.c" \
            $LIBGCC_OPT -ldl -lpthread
        if command -v llvm-strip-19 >/dev/null 2>&1; then
            llvm-strip-19 --strip-all "$STAGE/libengine-ui-hook.so"
        fi
    else
        echo "Error: neither arm-linux-gnueabihf-gcc nor zig is installed." >&2
        exit 1
    fi

    so_size=$(wc -c < "$STAGE/libengine-ui-hook.so")
    echo "libengine-ui-hook.so size: $so_size bytes"
    [ "$so_size" -le 2097152 ] || { echo "Error: .so exceeds 2 MiB ($so_size bytes)" >&2; exit 1; }

    if readelf -V "$STAGE/libengine-ui-hook.so" | grep -qE 'GLIBC_2\.(39\.|[4-9][0-9])'; then
        echo "Error: compiled hook needs glibc > 2.39!" >&2
        exit 1
    fi

    tar -C "$STAGE" -czf "$TAR" libengine-ui-hook.so rmx-lpd8
    echo "==> Bundle ready: $TAR"
}

case "$CMD" in
    stage-only)
        build_armhf_artifacts
        exit 0
        ;;
    test|status|rollback|permanent)
        [ -n "$TARGET" ] || { echo "Missing user@ip target." >&2; exit 2; }
        ;;
    *)
        echo "Usage: $0 {stage-only|test|status|rollback|permanent} [root@ip]" >&2
        exit 2
        ;;
esac

if [ "$CMD" = "test" ]; then
    build_armhf_artifacts
    echo "==> Copying bundle to $TARGET via SSH stream..."
    ssh "$TARGET" 'cat > /tmp/prime4-rmx-bundle.tar.gz' < "$TAR"
    ssh "$TARGET" 'sh -s' <<'REMOTE_TEST'
set -eu
arch=$(uname -m)
case "$arch" in armv7*) ;; *) echo "Unexpected target arch: $arch" >&2; exit 1 ;; esac

mkdir -p /data/enginex/rmx-backup /data/enginex/rmx-test /data/enginex/mods /data/enginex/rmx/banks
if [ ! -f /data/enginex/rmx-backup/libengine-ui-hook.so.orig ] && [ -f /etc/enginex/libengine-ui-hook.so ]; then
    cp -a /etc/enginex/libengine-ui-hook.so /data/enginex/rmx-backup/libengine-ui-hook.so.orig
    echo "Saved original hook backup to /data/enginex/rmx-backup/libengine-ui-hook.so.orig"
fi

rm -rf /data/enginex/mods/rmx-lpd8
tar -xzf /tmp/prime4-rmx-bundle.tar.gz -C /data/enginex/rmx-test
mv /data/enginex/rmx-test/rmx-lpd8 /data/enginex/mods/rmx-lpd8
rm -f /tmp/prime4-rmx-bundle.tar.gz

# CRITICAL PREFLIGHT: verify ELF loads & resolves every symbol on this hardware BEFORE touching Engine!
if ! LD_PRELOAD=/data/enginex/rmx-test/libengine-ui-hook.so /bin/sh -c 'echo HOOK_LOAD_OK'; then
    echo "PREFLIGHT FAILED: dynamic linker rejected new libengine-ui-hook.so; Engine left untouched!" >&2
    exit 1
fi
echo "Preflight LD_PRELOAD check PASSED on hardware!"

# Enable Mixxx Web UI on LAN (http://<PRIME4_IP>:17840/) for live control/learn
printf '0.0.0.0\n' > /data/enginex/rmx/http.bind

# Start enginex-rmxd daemon
/data/enginex/mods/rmx-lpd8/start.sh stop 2>/dev/null || true
/data/enginex/mods/rmx-lpd8/start.sh start

# Volatile RAM-only systemd override: rebooting automatically reverts to original hook!
mkdir -p /run/systemd/system/engine.service.d
cat > /run/systemd/system/engine.service.d/99-rmx-test.conf <<'CONF'
[Service]
Environment=ENGINEX_UI_HOOK=/data/enginex/rmx-test/libengine-ui-hook.so
CONF

systemctl daemon-reload
systemctl restart engine

sleep 3
echo "Engine status: $(systemctl is-active engine || true)"
/data/enginex/mods/rmx-lpd8/start.sh status || true
ls -l /dev/shm/enginex_rmx 2>/dev/null || true
REMOTE_TEST
    exit 0
fi

if [ "$CMD" = "status" ]; then
    ssh "$TARGET" 'sh -s' <<'REMOTE_STATUS'
set -u
echo "--- Arch & Kernel ---"
uname -a
echo "--- Engine service ---"
systemctl is-active engine || true
pid=$(pidof Engine 2>/dev/null || pgrep -xo Engine 2>/dev/null || true)
pid=${pid%% *}
echo "Engine PID: ${pid:-none}"
if [ -n "$pid" ]; then
    grep -o '/[^ ]*libengine-ui-hook\.so' "/proc/$pid/maps" 2>/dev/null | head -n 2 || true
fi
echo "--- RMX Daemon & SHM ---"
/data/enginex/mods/rmx-lpd8/start.sh status 2>/dev/null || echo "rmx-lpd8 not installed"
ls -lh /dev/shm/enginex_rmx 2>/dev/null || echo "SHM not active"
echo "--- ALSA MIDI devices ---"
cat /proc/asound/cards 2>/dev/null || true
ls -l /dev/snd/seq /dev/snd/midi* 2>/dev/null || true
echo "--- RMX State ---"
wget -qO- http://127.0.0.1:17840/api/state 2>/dev/null || echo "(HTTP check skipped: no wget)"
echo ""
REMOTE_STATUS
    exit 0
fi

if [ "$CMD" = "rollback" ]; then
    ssh "$TARGET" 'sh -s' <<'REMOTE_ROLLBACK'
set -eu
rm -f /run/systemd/system/engine.service.d/99-rmx-test.conf
rm -f /etc/systemd/system/engine.service.d/99-rmx-hook.conf 2>/dev/null || true
if [ -f /data/enginex/rmx-backup/libengine-ui-hook.so.orig ] && [ -w /etc/enginex/libengine-ui-hook.so ]; then
    : # original was kept untouched in /etc/enginex/libengine-ui-hook.so
fi
/data/enginex/mods/rmx-lpd8/start.sh stop 2>/dev/null || true
rm -f /data/enginex/ui/safe-mode /run/enginex/ui/safe-mode 2>/dev/null || true
systemctl daemon-reload
systemctl restart engine
echo "Rollback complete. Engine status: $(systemctl is-active engine || true)"
REMOTE_ROLLBACK
    exit 0
fi

if [ "$CMD" = "permanent" ]; then
    ssh "$TARGET" 'sh -s' <<'REMOTE_PERM'
set -eu
[ -f /data/enginex/rmx-test/libengine-ui-hook.so ] || { echo "Run 'test' first!" >&2; exit 1; }
if ! mount | grep -q ' on / .*ro'; then
    mkdir -p /etc/systemd/system/engine.service.d
    cat > /etc/systemd/system/engine.service.d/99-rmx-hook.conf <<'CONF'
[Service]
Environment=ENGINEX_UI_HOOK=/data/enginex/rmx-test/libengine-ui-hook.so
CONF
    systemctl daemon-reload
    echo "Installed persistent drop-in /etc/systemd/system/engine.service.d/99-rmx-hook.conf (original /etc/enginex/libengine-ui-hook.so preserved)."
else
    echo "Rootfs is read-only; keep using volatile /run/systemd/system/ drop-in or package into OTA bundle." >&2
    exit 1
fi
REMOTE_PERM
    exit 0
fi
