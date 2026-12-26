#!/bin/bash
# Mirror the guard's volatile fallback on a full /data; all hardware is stubbed.
set -euo pipefail
root=$(cd "$(dirname "$0")/../rootfs-overlay" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export ENGINEX_MIGRATION="$root/usr/libexec/enginex-migration"
export ENGINEX_UI_DIR="$tmp/ui" ENGINEX_GUARD_RUN_DIR="$tmp/run/guard"
export ENGINEX_SYS_ROOT="$tmp/sys" ENGINEX_PROC_ROOT="$tmp/proc"
export ENGINEX_RUN_ROOT="$tmp/run" ENGINEX_DEBUGFS_ROOT="$tmp/dbg"
export ENGINEX_DEV_ROOT="$tmp/dev" ENGINEX_DT_COMPAT="$tmp/compatible"
export ENGINEX_CONNMAN_SETTINGS="$tmp/settings" PATH="$tmp/bin:/usr/bin:/bin"
export LOG="$tmp/commands"
mkdir -p "$tmp"/{bin,ui,run/guard,sys/class/mmc_host/mmc1,proc/sys/vm,dbg/mmc1}
for cmd in rfkill az01-ethernet-speed; do
    printf '%s\n' '#!/bin/sh' 'echo "${0##*/} $*" >> "$LOG"' > "$tmp/bin/$cmd"
    chmod +x "$tmp/bin/$cmd"
done
touch "$tmp/sys/class/mmc_host/mmc1/cd-gpios"
echo sd_high_speed=1 > "$tmp/ui/settings.conf"
echo crash-loop > "$tmp/run/guard/safe-mode"
echo 60 > "$tmp/proc/sys/vm/swappiness"
echo 0x80000001 > "$tmp/dbg/mmc1/caps"

run_helpers() {
    : > "$LOG"
    sh "$root/usr/local/bin/enginex-debloat" --apply-runtime
    sh "$root/usr/local/bin/enginex-perf-tune"
    sh "$root/usr/local/bin/enginex-sd-highspeed" boot
}
rc=0
fail() { echo "FAIL: $*" >&2; rc=1; }
run_helpers
[[ $(cat "$LOG") == 'rfkill unblock wifi' ]] || fail "runtime applied extra settings: $(cat "$LOG")"
[[ $(cat "$tmp/proc/sys/vm/swappiness") == 60 ]] || fail 'tuned stock VM in safe mode'
[[ $(cat "$tmp/dbg/mmc1/caps") == 0x80000001 ]] || fail 'armed high speed in safe mode'
# Once the volatile marker is gone, the same boot settings are honored.
rm "$tmp/run/guard/safe-mode"
run_helpers
grep -qx 'rfkill unblock bluetooth' "$LOG" || fail 'normal radio setup skipped'
[[ $(cat "$tmp/proc/sys/vm/swappiness") == 10 ]] || fail 'normal VM tuning skipped'
[[ $(cat "$tmp/dbg/mmc1/caps") == 0x80000005 ]] || fail 'normal SD handling skipped'
exit "$rc"
