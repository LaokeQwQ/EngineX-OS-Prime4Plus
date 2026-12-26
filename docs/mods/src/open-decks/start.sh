#!/bin/sh
# Open Decks lifecycle for the deck's busybox sh. The Mod loader runs `start.sh start` when the Mod is
# enabled (and at boot) and `start.sh stop` when it is disabled. `start.sh serve` runs in the foreground.
# The helper only saves the lineup; the timer runs in QML, so stopping it (Performance Mode) is harmless.
set -eu
cd -- "$(dirname -- "$0")"
id=open-decks
state=${ENGINEX_MOD_STATE:-/data/enginex/mods-state}/$id
case "$(uname -m)" in
    aarch64|arm64) helper=$PWD/bin/open-decks-helper-arm64 ;;
    armv7*|armv8l|armhf|arm*) helper=$PWD/bin/open-decks-helper-armv7 ;;
    *) echo "open-decks: no helper for $(uname -m); expected armv7l or aarch64" >&2; exit 1 ;;
esac
[ -x "$helper" ] || { echo "open-decks: missing or non-executable $helper" >&2; exit 1; }

stop_helper() {
    if [ -f "$state/helper.pid" ]; then
        pid=$(cat "$state/helper.pid")
        # Only signal our own helper, never a recycled PID.
        if [ -r "/proc/$pid/cmdline" ] && tr '\0' ' ' <"/proc/$pid/cmdline" | grep -q "open-decks-helper"; then
            kill "$pid" 2>/dev/null || true
        fi
        rm -f "$state/helper.pid"
    fi
}

case "${1:-}" in
    serve)
        exec "$helper" serve
        ;;
    start)
        mkdir -p "$state"
        if ! "$helper" health >/dev/null 2>&1; then
            stop_helper
            nohup "$helper" serve >>"$state/helper.log" 2>&1 &
            echo "$!" >"$state/helper.pid"
        fi
        "$helper" health || { stop_helper; exit 1; }
        ;;
    stop)
        stop_helper
        ;;
    *) echo 'Usage: start.sh start|stop|serve' >&2; exit 2 ;;
esac
