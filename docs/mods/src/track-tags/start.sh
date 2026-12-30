#!/bin/sh
# Track Tags lifecycle for the deck's busybox sh. The mod loader runs `sh start.sh start`
# when the mod is switched on (and at boot) and `sh start.sh stop` when it is switched off.
# Starting always restarts the helper. The guard (0.41.0) starts it again when it stops by itself, with longer pauses.
set -eu
cd -- "$(dirname -- "$0")"
id=track-tags
state=${ENGINEX_MOD_STATE:-/data/enginex/mods-state}/$id
case "$(uname -m)" in
    aarch64|arm64) helper=$PWD/bin/track-tags-arm64 ;;
    armv7*|armv8l|armhf) helper=$PWD/bin/track-tags-armv7 ;;
    *) echo "No Track Tags helper for this CPU ($(uname -m))." >&2; exit 1 ;;
esac
[ -e "$helper" ] || { echo "No Track Tags helper in bin/ for this CPU ($(uname -m))." >&2; exit 1; }
mkdir -p "$state"
# An install that dropped the executable bit: run a copy from the mod's state folder.
if [ ! -x "$helper" ]; then
    chmod +x "$helper" 2>/dev/null || true
    if [ ! -x "$helper" ]; then
        # copy, then rename over the old copy: works while the old one is still running
        cp "$helper" "$state/.track-tags-helper.new"
        chmod +x "$state/.track-tags-helper.new"
        mv -f "$state/.track-tags-helper.new" "$state/track-tags-helper"
        helper=$state/track-tags-helper
    fi
fi
case "${1:-}" in
    start|enable|install)
        "$helper" stop || true
        [ ! -e "$state/helper.log" ] || mv -f "$state/helper.log" "$state/helper.log.1"
        # Own session where available, so the loader's 10 s time limit can't take the helper with it.
        # The last word is only there to know the process by (helper/port.go, runs).
        if command -v setsid >/dev/null 2>&1; then
            nohup setsid sh "$PWD/start.sh" guard track-tags >>"$state/helper.log" 2>&1 </dev/null &
        else
            nohup sh "$PWD/start.sh" guard track-tags >>"$state/helper.log" 2>&1 </dev/null &
        fi
        # Tell the loader it worked only once this new helper answers. 3: it runs, but has no answer or no port yet
        # (it keeps trying, the Track Tags window says so).
        code=0
        "$helper" health || code=$?
        [ "$code" -eq 0 ] || [ "$code" -eq 3 ] || { "$helper" stop || true; exit 1; }
        ;;
    guard)
        echo $$ >"$state/guard.pid"
        pause=1
        while :; do
            t=$(date +%s)
            code=0
            "$helper" serve || code=$?
            if [ "$code" -eq 0 ]; then exit 0; fi
            if [ $(($(date +%s) - t)) -gt 60 ]; then pause=1; fi
            if [ "$(wc -c <"$state/helper.log")" -gt 262144 ]; then : >"$state/helper.log"; fi
            echo "$(date '+%Y-%m-%d %H:%M:%S') The helper stopped (code $code). Starting it again in $pause s."
            sleep "$pause"
            pause=$((pause * 2))
            if [ "$pause" -gt 60 ]; then pause=60; fi
        done
        ;;
    stop|disable|uninstall)
        "$helper" stop
        ;;
    serve)
        exec "$helper" serve
        ;;
    *) echo 'Usage: start.sh start|stop' >&2; exit 2 ;;
esac
