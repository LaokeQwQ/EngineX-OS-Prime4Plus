#!/usr/bin/env bash
# Real-systemd regression test for Gen2 boot-activate.sh running inside engine.service's cgroup.
# Proves:
#   1) Old 'systemctl stop <unit> && restore && systemctl start' inside <unit>'s cgroup kills the
#      activator script mid-flight and leaves <unit> dead (regression canary that fails on 03edab3).
#   2) New engine.service drop-in 'ExecStartPre=-.../boot-activate.sh --restore-tz' + 'systemctl
#      restart --no-block <unit>' survives cgroup teardown, runs AFTER the unhooked Engine's
#      SIGTERM destructor flushed stale Engine.conf, writes TZEnvVar=Asia/Shanghai before the
#      hooked Engine starts, and brings the hooked Engine up active.
set -euo pipefail
export LC_ALL=C

if [ "$(id -u)" != 0 ] || [ "$(cat /proc/1/comm 2>/dev/null || :)" != systemd ]; then
    echo "test_gen2_systemd_activate: requires root on a live systemd host" >&2
    exit 2
fi

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TMP=$(mktemp -d /var/tmp/gen2-sysd-test.XXXXXX)
UNIT="enginex-gen2-cgtest-$$.service"
UNIT_FILE="/run/systemd/system/$UNIT"
DROPIN_DIR="/run/systemd/system/${UNIT}.d"

cleanup() {
    systemctl stop "$UNIT" >/dev/null 2>&1 || :
    systemctl reset-failed "$UNIT" >/dev/null 2>&1 || :
    rm -rf "$UNIT_FILE" "$DROPIN_DIR" "$TMP"
    systemctl daemon-reload >/dev/null 2>&1 || :
}
trap cleanup EXIT

# Extract real BOOT_ACTIVATE from build-data-bundle.py
DEST="$TMP/data/enginex"
mkdir -p "$DEST/bundle" "$DEST/state" "$TMP/zoneinfo/Asia" "$TMP/zoneinfo/Europe"
printf 'TZif2' > "$TMP/zoneinfo/Asia/Shanghai"
printf 'TZif2' > "$TMP/zoneinfo/Europe/London"
printf 'JP21\n' > "$TMP/product-code"
# boot-activate.sh switches on beside Engine 5.4.0 only and reads that from its build ID: a file with the note where Engine has it.
python3 -I -c 'import sys; sys.stdout.buffer.write(b"\0" * 0x1f0 + bytes.fromhex("040000001400000003000000474e5500" + "1e672e735deaef5f96f66a89bd0c22fc7942f47a") + b"\0" * 64)' > "$TMP/engine-540"

python3 -I - "$REPO" "$DEST/bundle/boot-activate.sh" << 'PY'
import importlib.util, pathlib, sys
repo, out = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
spec = importlib.util.spec_from_file_location("bdb", repo / "tools/az01-packer/build-data-bundle.py")
bdb = importlib.util.module_from_spec(spec); spec.loader.exec_module(bdb)
out.write_text(bdb.boot_activate(migrate=""))
PY
chmod 0755 "$DEST/bundle/boot-activate.sh"

# Mock Engine (Type=forking like stock /usr/Engine/Scripts/runengine):
# - When unhooked (ENGINEX_TEST_HOOKED!=1): spawns $1 activator inside its own cgroup, and on SIGTERM
#   simulates QSettings::~QSettings() flushing stale TZEnvVar=Europe/London to Engine.conf!
# - When hooked (ENGINEX_TEST_HOOKED=1): records the TZEnvVar present in Engine.conf at startup and sleeps.
cat > "$TMP/mock-runengine.sh" << 'EOF'
#!/bin/sh
WORK=$1
ACTIVATOR=$2
CONF="$WORK/data/.config/jp21.user.settings/AIR Music Technology/Engine.conf"
(
    if [ "${ENGINEX_TEST_HOOKED:-0}" = 1 ]; then
        cp "$CONF" "$WORK/hooked-startup-Engine.conf" 2>/dev/null || :
        echo "HOOKED_RUNNING" > "$WORK/hooked-ready"
        trap 'exit 0' TERM INT
        while :; do sleep 1 & wait $! || :; done
    else
        trap 'mkdir -p "$(dirname "$CONF")"; printf "[TimeDateSettings]\nTZEnvVar=Europe/London\n" > "$CONF"; echo DESTRUCTOR_RAN > "$WORK/destructor-ran"; exit 0' TERM
        "$ACTIVATOR" >"$WORK/activator.log" 2>&1 &
        while :; do sleep 1 & wait $! || :; done
    fi
) </dev/null >/dev/null 2>&1 &
echo $! > "$WORK/engine.pid"
EOF
chmod 0755 "$TMP/mock-runengine.sh"

# --- Phase 1: Prove the OLD 'stop -> restore -> start' inside the unit's cgroup FAILS (leaves unit dead) ---
cat > "$TMP/old-activator.sh" << EOF
#!/bin/sh
sleep 0.2
systemctl stop "$UNIT"
echo "SHOULD_NEVER_REACH" > "$TMP/old-survived"
systemctl start --no-block "$UNIT"
EOF
chmod 0755 "$TMP/old-activator.sh"

cat > "$UNIT_FILE" << EOF
[Unit]
Description=EngineX Gen2 cgroup self-stop regression canary ($$)

[Service]
Type=forking
PIDFile=$TMP/engine.pid
ExecStart=$TMP/mock-runengine.sh $TMP $TMP/old-activator.sh
Restart=on-failure
EOF

systemctl daemon-reload
systemctl start "$UNIT"
for _ in $(seq 1 30); do
    ! systemctl is-active --quiet "$UNIT" && break
    sleep 0.1
done
sleep 0.3
if systemctl is-active --quiet "$UNIT" || [ -e "$TMP/old-survived" ]; then
    echo "FAIL: old stop->write->start unexpectedly survived cgroup teardown" >&2
    exit 1
fi
echo "PASS 1 (canary): confirmed old 'systemctl stop' inside engine.service cgroup kills activator and leaves service dead"

# --- Phase 2: Prove NEW ExecStartPre=-.../boot-activate.sh --restore-tz + 'systemctl restart --no-block' SUCCEEDS ---
rm -f "$TMP/destructor-ran" "$TMP/hooked-ready" "$TMP/hooked-startup-Engine.conf"
QCONF="$TMP/data/.config/jp21.user.settings/AIR Music Technology/Engine.conf"
mkdir -p "$(dirname "$QCONF")"
printf '[TimeDateSettings]\nTZEnvVar=Europe/London\n' > "$QCONF"
touch -d '2026-11-10T00:00:00Z' "$QCONF"
printf 'Asia/Shanghai\n' > "$DEST/state/timezone"
touch -d '2026-11-11T00:00:00Z' "$DEST/state/timezone"

# The hooked start goes through engine-ui-guard since #140. This stand-in does what the real
# "service" mode does: the Engine counts as hooked only when the drop-in handed over the hook path.
mkdir -p "$DEST/bundle/bin" "$TMP/units"
cat > "$DEST/bundle/bin/engine-ui-guard" << EOF
#!/bin/sh
[ "\${1:-}" = service ] || exit 0
shift
[ "\${ENGINEX_UI_HOOK:-}" != "$DEST/bundle/lib/libengine-ui-hook.so" ] || export ENGINEX_TEST_HOOKED=1
exec "\$@"
EOF
chmod 0755 "$DEST/bundle/bin/engine-ui-guard"

# Build an isolated copy of the real boot-activate.sh targeting ONLY our transient $UNIT and $TMP paths.
# Every substitution must match, and no other unit or systemctl call may remain: when boot-activate.sh
# changes, the test stops here instead of running the real script against the build host's systemd.
python3 -I - "$DEST/bundle/boot-activate.sh" "$TMP/isolated-boot-activate.sh" "$UNIT" "$DROPIN_DIR" "$TMP" << 'PY'
import pathlib, re, sys
src, dst, unit, dropin_dir, tmp = sys.argv[1:]
s = pathlib.Path(src).read_text()

def sub(old, new):
    global s
    if old not in s:
        sys.exit(f"FAIL: boot-activate.sh no longer contains {old!r}: update the isolation in this test")
    s = s.replace(old, new)

# The engine.service drop-in is the one real systemd path; every other unit file stays in the work dir.
sub("/run/systemd/system/engine.service.d", "@DROPIN@")
sub("/run/systemd/system/", f"{tmp}/units/")
sub("/run/systemd/system", f"{tmp}/units")
sub("@DROPIN@", dropin_dir)
sub("Wants=enginex-stream-sync.service engine-guardian.service\n", "")
sub("After=enginex-stream-sync.service\n", "")
sub("/data/enginex/cache/engine", f"{tmp}/data/enginex/cache/engine")
sub("engine-ui-guard service /usr/Engine/Scripts/runengine",
    f"engine-ui-guard service {tmp}/mock-runengine.sh {tmp} {tmp}/new-activator-wrapper.sh")
sub("/usr/Engine/Scripts/engine", f"{tmp}/no-vendor-engine-script")
sub("ExecStartPre=/bin/mkdir -p -m 0700 /tmp/enginex-engine-home\n",
    f"Environment=ENGINEX_CUSTOM={tmp}/data/enginex ENGINEX_CONFIG_DIR={tmp}/data/.config ENGINEX_ZONEINFO_DIR={tmp}/zoneinfo ENGINEX_PRODUCT_CODE_FILE={tmp}/product-code ENGINEX_TZ_NEWER_MARKER={tmp}/tz-newer ENGINEX_MEDIA_ROOT={tmp}/no-media ENGINEX_CONVERT_MARK={tmp}/converted\n")
sub("EnvironmentFile=-/data/enginex/ui-scale.env\n", "")
# #234: the cleanup of an older release's /run names stops a host unit and removes host /run
# files; it is covered by test_data_bundle.py with stand-ins, never here.
sub("\nleave_old_names\n", "\n: # leave_old_names: test_data_bundle.py covers it\n")
sub("$bundle_dir/boot-activate.sh --restore-tz", f"{dst} --restore-tz")
sub("$bundle_dir/boot-activate.sh --convert-mounted", f"{dst} --convert-mounted")
sub("/run/systemd/journald.conf.d/enginex.conf", f"{tmp}/journald.conf")
sub("/run/systemd/journald.conf.d", f"{tmp}/journald.d")
sub("/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf", f"{tmp}/ntp.conf")
sub("/run/systemd/timesyncd.conf.d", f"{tmp}/ntp.d")
sub("/run/udev/rules.d", f"{tmp}/udev")
sub("/run/enginex", f"{tmp}/run-enginex")
sub("accounts=${ENGINEX_STREAMING_ACCOUNTS:-/data/StreamingAccounts.json}", f"accounts={tmp}/data/StreamingAccounts.json")
sub('systemctl restart --no-block $noblock || :', ":")
sub('systemctl start --no-block $start_units || :', ":")
sub('systemctl start --no-block enginex-data-grow.service || :', ":")
sub('[ ! -x "$bin_dir/enginex-sd-highspeed" ] || systemctl start --no-block enginex-sd-highspeed.service || :', ":")
sub('[ "$journald_changed" = 0 ] || systemctl reload-or-restart --no-block systemd-journald.service 2>/dev/null || :', ":")
sub('[ -z "$old_units" ] || systemctl stop $old_units 2>/dev/null || :', ":")
sub('systemctl start enginex-computer-mode-panel.service || :', ":")  # #571: only with "With VIEW" chosen, tests/test_computer_mode_start.sh covers it
sub('pgrep -x "enginex-suite|$legacy_suite" 2>/dev/null', ":")
sub("engine.service", unit)
# What may still reach systemd: the reload and restart of our unit, and unused
# branches (no legacy units and no edisksd hook in this fixture).
allowed = ("systemctl daemon-reload", f"systemctl restart --no-block {unit}",
           "systemctl stop ${legacy_deemix_unit}", "systemctl reset-failed ${legacy_deemix_unit}",
           "systemctl restart edisksd.service")
for line in s.splitlines():
    if "systemctl " in line and not line.lstrip().startswith("#") and not any(a in line for a in allowed):
        sys.exit(f"FAIL: boot-activate.sh has a systemctl call this test does not isolate: {line.strip()}")
for path in re.findall(r"/run/systemd/system/[^\s\"']*", s):
    if not path.startswith(dropin_dir):
        sys.exit(f"FAIL: boot-activate.sh writes a unit this test does not isolate: {path}")
pathlib.Path(dst).write_text(s)
PY
chmod 0755 "$TMP/isolated-boot-activate.sh"

cat > "$TMP/new-activator-wrapper.sh" << EOF
#!/bin/sh
sleep 0.2
export ENGINEX_CUSTOM="$DEST"
export ENGINEX_CONFIG_DIR="$TMP/data/.config"
export ENGINEX_ZONEINFO_DIR="$TMP/zoneinfo"
export ENGINEX_PRODUCT_CODE_FILE="$TMP/product-code"
export ENGINEX_TZ_NEWER_MARKER="$TMP/tz-newer"
export ENGINEX_TIMESYNC_LIB_DIR="$TMP/missing-var-lib"
export ENGINEX_UDEV_RUN_DIR="$TMP/udev"
export ENGINEX_ENGINE_BIN="$TMP/engine-540"
exec "$TMP/isolated-boot-activate.sh"
EOF
chmod 0755 "$TMP/new-activator-wrapper.sh"

cat > "$UNIT_FILE" << EOF
[Unit]
Description=EngineX Gen2 ExecStartPre restore test ($$)

[Service]
Type=forking
PIDFile=$TMP/engine.pid
ExecStart=$TMP/mock-runengine.sh $TMP $TMP/new-activator-wrapper.sh
Restart=on-failure
EOF

systemctl daemon-reload
systemctl start "$UNIT"

for _ in $(seq 1 50); do
    [ -f "$TMP/hooked-ready" ] && break
    sleep 0.1
done

[ -f "$TMP/destructor-ran" ] || { cat "$TMP/activator.log" >&2 || :; systemctl status "$UNIT" --no-pager >&2 || :; echo "FAIL: unhooked Engine SIGTERM destructor did not run" >&2; exit 1; }
[ -f "$TMP/hooked-ready" ] || { echo "FAIL: hooked Engine never started after boot-activate.sh" >&2; exit 1; }
systemctl is-active --quiet "$UNIT" || { echo "FAIL: $UNIT is not active after restart" >&2; exit 1; }
grep -Fqx "TZEnvVar=Asia/Shanghai" "$TMP/hooked-startup-Engine.conf" || {
    cat "$TMP/hooked-startup-Engine.conf" >&2 || :
    echo "FAIL: hooked Engine did not see TZEnvVar=Asia/Shanghai at startup (destructor race or ExecStartPre missed)" >&2
    exit 1
}
echo "PASS 2: real systemd restarted $UNIT from inside its own cgroup; ExecStartPre=--restore-tz ran after old destructor and hooked Engine booted active with TZEnvVar=Asia/Shanghai"
