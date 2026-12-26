#!/bin/sh
# Official busybox sh lifecycle for EngineX Mod Manager (`start.sh start|stop|status|serve`).
set -eu

cd -- "$(dirname -- "$0")"
MOD_ID=rmx-lpd8
STATE=${ENGINEX_MOD_STATE:-/data/enginex/mods-state}/$MOD_ID
PID_FILE="$STATE/rmx.pid"
ARCH=$(uname -m)

case "$ARCH" in
    armv7*|armv8l|armhf) BIN="$PWD/bin/enginex-rmxd-armhf" ;;
    aarch64|arm64)       BIN="$PWD/bin/enginex-rmxd-aarch64" ;;
    x86_64)              BIN="$PWD/bin/enginex-rmxd-x86_64" ;;
    *)
        echo "$MOD_ID: unsupported architecture: $ARCH" >&2
        exit 1
        ;;
esac

if [ ! -x "$BIN" ]; then
    echo "$MOD_ID: binary missing or not executable: $BIN" >&2
    exit 1
fi

is_running() {
    [ -f "$PID_FILE" ] || return 1
    pid=$(cat "$PID_FILE" 2>/dev/null || true)
    [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}

case "${1:-start}" in
    serve)
        exec "$BIN"
        ;;
    start|enable|install)
        mkdir -p "$STATE" /data/enginex/rmx/banks
        if [ -f /data/enginex/rmx/http.bind ]; then
            RMX_HTTP_BIND=$(cat /data/enginex/rmx/http.bind 2>/dev/null || true)
            export RMX_HTTP_BIND
        fi
        if is_running && "$BIN" --health >/dev/null 2>&1; then
            exit 0
        fi
        if is_running; then
            kill "$(cat "$PID_FILE")" 2>/dev/null || true
            rm -f "$PID_FILE"
        fi
        nohup "$BIN" </dev/null >/tmp/enginex-rmxd.log 2>&1 &
        echo "$!" >"$PID_FILE"
        i=0
        while [ "$i" -lt 30 ]; do
            if "$BIN" --health >/dev/null 2>&1; then
                exit 0
            fi
            sleep 0.1 2>/dev/null || sleep 1
            i=$((i + 1))
        done
        echo "$MOD_ID: daemon started without HTTP health response (check /tmp/enginex-rmxd.log)" >&2
        is_running
        ;;
    stop|disable|uninstall)
        if [ -f "$PID_FILE" ]; then
            pid=$(cat "$PID_FILE" 2>/dev/null || true)
            if [ -n "$pid" ]; then
                kill "$pid" 2>/dev/null || true
                sleep 0.2 2>/dev/null || true
                kill -9 "$pid" 2>/dev/null || true
            fi
            rm -f "$PID_FILE"
        fi
        ;;
    status)
        if is_running && "$BIN" --health >/dev/null 2>&1; then
            echo "$MOD_ID: running (pid $(cat "$PID_FILE"))"
            exit 0
        fi
        echo "$MOD_ID: stopped"
        exit 1
        ;;
    *)
        echo "Usage: start.sh [start|stop|status|serve]" >&2
        exit 2
        ;;
esac
