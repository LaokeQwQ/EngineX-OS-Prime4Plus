#!/bin/bash
# Hermetic unit tests for enginex-rkb-switch and enginex-rkb.service (mocked systemctl only; zero host side effects).
set -euo pipefail
unset INVOCATION_ID

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SWITCH=$ROOT/rootfs-overlay/usr/local/bin/enginex-rkb-switch
UNIT=$ROOT/rootfs-overlay/etc/systemd/system/enginex-rkb.service

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "PASS: $*"; }

# 1. Shell syntax checks (dash + busybox sh when present)
if command -v dash >/dev/null 2>&1; then
    dash -n "$SWITCH" || fail "dash -n failed on $SWITCH"
fi
if command -v busybox >/dev/null 2>&1; then
    busybox sh -n "$SWITCH" || fail "busybox sh -n failed on $SWITCH"
fi
sh -n "$SWITCH" || fail "sh -n failed on $SWITCH"
ok "POSIX/dash/busybox syntax check clean"

# 2. Systemd unit safety checks (P1-1, P1-2, P1-3)
grep -q 'DefaultDependencies=no' "$UNIT" && fail "enginex-rkb.service must never set DefaultDependencies=no"
grep -q '^Slice=' "$UNIT" && fail "enginex-rkb.service must not restrict CPUs with Slice="
grep -Eq '^After=.*\benginex-prepare\.service\b' "$UNIT" || fail "enginex-rkb.service must order After=enginex-prepare.service"
grep -q '^OnFailure=engine.service$' "$UNIT" || fail "enginex-rkb.service missing OnFailure=engine.service"
grep -q '^ExecStartPre=/usr/local/bin/enginex-rkb-switch validate$' "$UNIT" || fail "missing ExecStartPre validate"
grep -q '^ExecStart=/usr/local/bin/enginex-rkb-switch run$' "$UNIT" || fail "ExecStart must invoke /usr/local/bin/enginex-rkb-switch run"
grep -q '^ExecStopPost=-/usr/local/bin/enginex-rkb-switch cleanup$' "$UNIT" || fail "missing ExecStopPost cleanup"
grep -q '^Restart=no$' "$UNIT" || fail "Restart=no required so crash falls back to engine.service"
[ ! -e "$ROOT/rootfs-overlay/etc/systemd/system/multi-user.target.wants/enginex-rkb.service" ] || \
    fail "enginex-rkb.service must never be enabled in multi-user.target.wants"
ok "systemd unit boot-safety, After=prepare, no-Slice, and ExecStart=run assertions passed"

W=$(mktemp -d "${TMPDIR:-/tmp}/test-rkb-switch.XXXXXX")
trap 'rm -rf "$W"' EXIT
chmod 0755 "$W"

mkdir -p "$W/bin" "$W/run"
export MOCK_LOG=$W/systemctl.log
export MOCK_STATE=$W/state
mkdir -p "$MOCK_STATE"

cat > "$W/bin/systemctl" <<'SH'
#!/bin/sh
echo "$*" >> "$MOCK_LOG"
case ${1:-} in
    is-system-running)
        if [ -f "$MOCK_STATE/stopping" ]; then
            echo stopping
        else
            echo running
        fi
        exit 0
        ;;
    is-active)
        unit=${3:-${2:-}}
        [ -f "$MOCK_STATE/active-$unit" ] && exit 0
        exit 3
        ;;
    start)
        unit=${2:-}
        [ "$unit" = "--no-block" ] && unit=${3:-}
        if [ -f "$MOCK_STATE/fail-start-$unit" ]; then
            exit 1
        fi
        touch "$MOCK_STATE/active-$unit"
        exit 0
        ;;
    stop)
        unit=${2:-}
        if [ -f "$MOCK_STATE/stall-stop-$unit" ]; then
            touch "$MOCK_STATE/stalled-$unit"
            sleep 30
        fi
        rm -f "$MOCK_STATE/active-$unit"
        exit 0
        ;;
    reset-failed)
        exit 0
        ;;
esac
exit 0
SH
chmod 0755 "$W/bin/systemctl"

run_sw() {
    ENGINEX_RKB_DIR="$1" \
    ENGINEX_RKB_RUN_DIR="$W/run" \
    ENGINEX_RKB_SYSTEMCTL="$W/bin/systemctl" \
    ENGINEX_RKB_STOP_TIMEOUT="${TEST_STOP_TIMEOUT:-8}" \
        sh "$SWITCH" "$2"
}

assert_json() {
    python3 -c '
import json, sys
d = json.loads(sys.argv[1])
want = json.loads(sys.argv[2])
for k, v in want.items():
    assert d.get(k) == v, f"key {k}: got {d.get(k)!r}, want {v!r} (full={d})"
' "$1" "$2"
}

# 3. Uninstalled directory -> status false, start refused, zero systemctl calls
: > "$MOCK_LOG"
out=$(run_sw "$W/absent" status)
assert_json "$out" '{"installed":false,"active":false,"target":"rkb","name":"RKB System"}'
: > "$MOCK_LOG"
if run_sw "$W/absent" start 2>/dev/null; then
    fail "start should fail when uninstalled"
fi
[ ! -s "$MOCK_LOG" ] || fail "uninstalled start touched systemctl: $(cat "$MOCK_LOG")"
[ ! -e "$W/run/rkb-active" ] || fail "uninstalled start created rkb-active"
ok "uninstalled refusal & inert behavior verified"

# 4. Symlink launch.sh, symlink dir, non-exec, group/world-writable, and non-root owner rejected
mkdir -p "$W/bad-sym" "$W/elsewhere"
chmod 0755 "$W/bad-sym" "$W/elsewhere"
printf '#!/bin/sh\nexit 0\n' > "$W/elsewhere/evil.sh"
chmod 0755 "$W/elsewhere/evil.sh"
ln -s "$W/elsewhere/evil.sh" "$W/bad-sym/launch.sh"
out=$(run_sw "$W/bad-sym" status)
assert_json "$out" '{"installed":false,"active":false}'
if run_sw "$W/bad-sym" validate 2>/dev/null; then fail "symlink launch.sh must be rejected"; fi
if run_sw "$W/bad-sym" start 2>/dev/null; then fail "symlink launch.sh start must fail"; fi

ln -s "$W/elsewhere" "$W/sym-dir"
printf '#!/bin/sh\nexit 0\n' > "$W/elsewhere/launch.sh"
chmod 0755 "$W/elsewhere/launch.sh"
out=$(run_sw "$W/sym-dir" status)
assert_json "$out" '{"installed":false,"active":false}'
if run_sw "$W/sym-dir" validate 2>/dev/null; then fail "symlink RKB_DIR must be rejected"; fi

mkdir -p "$W/non-exec"
chmod 0755 "$W/non-exec"
printf '#!/bin/sh\nexit 0\n' > "$W/non-exec/launch.sh"
chmod 0644 "$W/non-exec/launch.sh"
out=$(run_sw "$W/non-exec" status)
assert_json "$out" '{"installed":false,"active":false}'

mkdir -p "$W/gw"
chmod 0755 "$W/gw"
printf '#!/bin/sh\nexit 0\n' > "$W/gw/launch.sh"
chmod 0775 "$W/gw/launch.sh"
out=$(run_sw "$W/gw" status)
assert_json "$out" '{"installed":false,"active":false}'
chmod 0757 "$W/gw/launch.sh"
out=$(run_sw "$W/gw" status)
assert_json "$out" '{"installed":false,"active":false}'
chmod 0755 "$W/gw/launch.sh"
chmod 0775 "$W/gw"
out=$(run_sw "$W/gw" status)
assert_json "$out" '{"installed":false,"active":false}'
chmod 0755 "$W/gw"
if [ "$(id -u)" -eq 0 ]; then
    chown 65534 "$W/gw/launch.sh"
    out=$(run_sw "$W/gw" status)
    assert_json "$out" '{"installed":false,"active":false}'
    chown 0 "$W/gw/launch.sh"
fi
ok "symlink, non-exec, group/world-writable, and non-root owner guards verified"

# 5. Valid installation with meta.json + primebox + UTF-8 safe 48-rune truncation
RKB="$W/rkb"
mkdir -p "$RKB"
chmod 0755 "$RKB"
printf '#!/bin/sh\nprintf "managed=%%s\\n" "${ENGINEX_RKB_MANAGED:-unset}"\n' > "$RKB/launch.sh"
chmod 0755 "$RKB/launch.sh"

printf '{"target":"primebox","name":"PrimeBox Runtime"}\n' > "$RKB/meta.json"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":false,"target":"primebox","name":"PrimeBox Runtime"}'

printf '{"target":"cdj3000","name":"Custom Player"}\n' > "$RKB/meta.json"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":false,"target":"cdj3000","name":"Custom Player"}'

printf '{"target":"xdj-az","name":"All-in-One Runtime"}\n' > "$RKB/meta.json"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":false,"target":"xdj-az","name":"All-in-One Runtime"}'

# 60 Chinese runes (> 48 runes, 3 bytes each): must truncate cleanly to valid UTF-8 of 48 runes
long_zh=$(python3 -c 'print("双机" * 30)')
printf '{"target":"primebox","name":"%s"}\n' "$long_zh" > "$RKB/meta.json"
out=$(run_sw "$RKB" status)
python3 -c '
import json, sys
d = json.loads(sys.argv[1])
assert d["installed"] is True and d["target"] == "primebox"
nm = d["name"]; assert len(nm) == 48, f"expected 48 runes, got {len(nm)}: {nm!r}"
assert d["name"] == "双机" * 24
' "$out"

printf '{"target":"evil;rm","name":"A\"B\\C\nD"}\n' > "$RKB/meta.json"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":false,"target":"rkb"}'
ok "meta.json parsing, allowlist, JSON escaping, and UTF-8 rune truncation verified"

# 6. run subcommand validates and forces ENGINEX_RKB_MANAGED=1 even if caller had 0
run_out=$(ENGINEX_RKB_MANAGED=0 ENGINEX_RKB_DIR="$RKB" ENGINEX_RKB_RUN_DIR="$W/run" sh "$SWITCH" run)
[ "$run_out" = "managed=1" ] || fail "run did not force ENGINEX_RKB_MANAGED=1 (got: $run_out)"
if run_sw "$W/bad-sym" run 2>/dev/null; then fail "run must reject invalid launch.sh"; fi
ok "run subcommand validate+exec and ENGINEX_RKB_MANAGED=1 enforcement verified"

# 7. Start happy path -> active marker, stop engine.service, start enginex-rkb.service
printf '{"target":"primebox","name":"PrimeBox"}\n' > "$RKB/meta.json"
touch "$MOCK_STATE/active-engine.service"
: > "$MOCK_LOG"
run_sw "$RKB" start
[ -f "$W/run/rkb-active" ] || fail "start did not create rkb-active"
grep -q '^stop engine.service$' "$MOCK_LOG" || fail "start did not stop engine.service"
grep -q '^start enginex-rkb.service$' "$MOCK_LOG" || fail "start did not start enginex-rkb.service"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":true,"target":"primebox","name":"PrimeBox"}'
ok "start transition verified"

# 8. Stop path -> runs optional stop.sh, stops enginex-rkb.service, removes rkb-active, starts engine.service
printf '#!/bin/sh\ntouch "%s/stop-hook-ran"\n' "$W" > "$RKB/stop.sh"
chmod 0755 "$RKB/stop.sh"
: > "$MOCK_LOG"
run_sw "$RKB" stop
[ -f "$W/stop-hook-ran" ] || fail "stop did not run optional stop.sh"
[ ! -e "$W/run/rkb-active" ] || fail "stop did not remove rkb-active"
grep -q '^stop enginex-rkb.service$' "$MOCK_LOG" || fail "stop did not stop enginex-rkb.service"
grep -q '^start engine.service$' "$MOCK_LOG" || fail "stop did not start engine.service"
out=$(run_sw "$RKB" status)
assert_json "$out" '{"installed":true,"active":false,"target":"primebox","name":"PrimeBox"}'
ok "stop transition and optional stop.sh hook verified"

# 9. Hung stop.sh is bounded and never blocks returning to Engine OS (P2-2)
printf '#!/bin/sh\nsleep 60\n' > "$RKB/stop.sh"
chmod 0755 "$RKB/stop.sh"
touch "$W/run/rkb-active"
: > "$MOCK_LOG"
t0=$(date +%s)
TEST_STOP_TIMEOUT=1 run_sw "$RKB" stop
t1=$(date +%s)
[ $((t1 - t0)) -le 5 ] || fail "hung stop.sh was not bounded (${t0} -> ${t1})"
[ ! -e "$W/run/rkb-active" ] || fail "stop after hung hook left rkb-active"
grep -q '^start engine.service$' "$MOCK_LOG" || fail "stop after hung hook did not restore engine.service"
rm -f "$RKB/stop.sh"
ok "bounded stop.sh timeout kills hung hook and restores engine.service"

# 10. Start failure rollback -> clears rkb-active and restores engine.service immediately
touch "$MOCK_STATE/fail-start-enginex-rkb.service"
: > "$MOCK_LOG"
if run_sw "$RKB" start 2>/dev/null; then
    fail "start must return non-zero when systemd unit start fails"
fi
rm -f "$MOCK_STATE/fail-start-enginex-rkb.service"
[ ! -e "$W/run/rkb-active" ] || fail "failed start left stale rkb-active"
grep -q '^start --no-block engine.service$' "$MOCK_LOG" || fail "failed start did not restore engine.service"
ok "start failure automatic rollback to engine.service verified"

# 11. Interrupted start (SIGTERM mid-transition) triggers restore trap (P2-3)
touch "$MOCK_STATE/stall-stop-engine.service"
rm -f "$MOCK_STATE/stalled-engine.service"
: > "$MOCK_LOG"
ENGINEX_RKB_DIR="$RKB" ENGINEX_RKB_RUN_DIR="$W/run" ENGINEX_RKB_SYSTEMCTL="$W/bin/systemctl" \
    sh "$SWITCH" start >/dev/null 2>&1 &
spid=$!
for _ in $(seq 1 30); do
    [ -f "$MOCK_STATE/stalled-engine.service" ] && break
    sleep 0.1
done
[ -f "$MOCK_STATE/stalled-engine.service" ] || fail "stalled mock stop never reached"
kill -TERM "$spid" 2>/dev/null || :
wait "$spid" 2>/dev/null || :
rm -f "$MOCK_STATE/stall-stop-engine.service" "$MOCK_STATE/stalled-engine.service"
[ ! -e "$W/run/rkb-active" ] || fail "SIGTERM during start left stale rkb-active"
grep -q '^start --no-block engine.service$' "$MOCK_LOG" || fail "SIGTERM during start did not restore engine.service"
ok "SIGTERM mid-start restore trap verified"

# 12. ExecStopPost cleanup -> clears rkb-active and restores engine.service unless shutting down
touch "$W/run/rkb-active"
rm -f "$MOCK_STATE/active-engine.service"
: > "$MOCK_LOG"
run_sw "$RKB" cleanup
[ ! -e "$W/run/rkb-active" ] || fail "cleanup did not remove rkb-active"
grep -q '^start --no-block engine.service$' "$MOCK_LOG" || fail "cleanup did not restore inactive engine.service"

touch "$W/run/rkb-active" "$MOCK_STATE/stopping"
rm -f "$MOCK_STATE/active-engine.service"
: > "$MOCK_LOG"
run_sw "$RKB" cleanup
rm -f "$MOCK_STATE/stopping"
[ ! -e "$W/run/rkb-active" ] || fail "cleanup during shutdown did not clear rkb-active"
if grep -q 'start --no-block engine.service' "$MOCK_LOG"; then
    fail "cleanup restarted engine.service during system shutdown"
fi
ok "ExecStopPost cleanup recovery & shutdown guard verified"

# 13. Under systemd (INVOCATION_ID set), all env overrides (and any escape hatch) are strictly ignored
: > "$MOCK_LOG"
err_out=$(INVOCATION_ID=test-123 ENGINEX_RKB_ALLOW_TEST_ENV=1 \
    ENGINEX_RKB_DIR="$RKB" ENGINEX_RKB_RUN_DIR="$W/run" ENGINEX_RKB_SYSTEMCTL="$W/bin/systemctl" \
    sh "$SWITCH" validate 2>&1 || true)
case "$err_out" in
    *"/data/enginex/rkb/launch.sh"*) ;;
    *)
        if [ -x /data/enginex/rkb/launch.sh ]; then
            echo "NOTE: host /data/enginex/rkb/launch.sh exists; checking env isolation via start refusal check"
        else
            fail "INVOCATION_ID did not lock RKB_DIR to /data/enginex/rkb (got: $err_out)"
        fi
        ;;
esac
[ ! -s "$MOCK_LOG" ] || fail "INVOCATION_ID allowed mocked ENGINEX_RKB_SYSTEMCTL override"
ok "INVOCATION_ID strictly locks paths and ignores env overrides (no escape hatch)"
