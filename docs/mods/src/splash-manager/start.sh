#!/bin/sh
# Splash Manager lifecycle (busybox sh): static Go binary picked by uname -m.
set -eu
cd -- "$(dirname -- "$0")"
state=${ENGINEX_MOD_STATE:-/data/enginex/mods-state}/splash-manager
machine=$(uname -m)
case "$machine" in
    aarch64|arm64) bin=bin/splash-server-arm64 ;;
    arm*|armv7*|armv8l|armhf) bin=bin/splash-server-armv7 ;;
    *) echo "Unsupported CPU architecture ($machine); expected armv7l or aarch64 in $PWD/bin." >&2; exit 1 ;;
esac
chmod 755 "$bin" 2>/dev/null || true
[ -x "$bin" ] || { echo "Missing or non-executable binary: $PWD/$bin" >&2; exit 1; }
bin=$PWD/$bin
case "${1:-serve}" in
    serve)
        exec "$bin" serve
        ;;
    start|enable|install)
        mkdir -p "$state"
        "$bin" stop
        "$bin" reapply
        nohup "$bin" serve >"$state/server.log" 2>&1 &
        echo "$!" >"$state/server.pid"
        "$bin" health || {
            "$bin" stop || true
            echo "ERROR: splash-server failed to start. Check $state/server.log" >&2
            exit 1
        }
        ;;
    stop|disable|uninstall)
        "$bin" stop
        "$bin" restore
        ;;
    *)
        echo 'Usage: start.sh [start|stop|serve]' >&2
        exit 2
        ;;
esac
