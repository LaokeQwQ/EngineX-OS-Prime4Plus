#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
: "${ENGINEX_EXPORT_BIN:?set ENGINEX_EXPORT_BIN to the standalone EngineX exporter}"
: "${FREEDJ_BIN:?set FREEDJ_BIN to freedj-3000's opendeck binary}"
: "${MEDIA_ROOT:?set MEDIA_ROOT to a test stick containing PIONEER/rekordbox/export.pdb}"
: "${FREEDJ_TRACK:?set FREEDJ_TRACK to an audio file for freedj}"
PY_ROOT=${PY_ROOT:-"$ROOT/../python-prodj-link"}
RUN=${RUN:-"$ROOT/runs/prolink-interop"}
mkdir -p "$RUN/logs" "$RUN/pcaps"
printf 'prolink_share=1\nverbose_log=1\n' >/tmp/prolink-settings
"$ROOT/tools/prolink-interop/lab-net.sh" setup
trap '"$ROOT/tools/prolink-interop/lab-net.sh" down' EXIT INT TERM
(timeout 28 tcpdump -i brpl-interop -nn -s 0 -w "$RUN/pcaps/live.pcap" 'udp port 50000 or udp port 50001 or udp port 50002 or tcp port 1051 or tcp port 12523 or udp port 111' >"$RUN/logs/tcpdump.log" 2>&1) &
TCPDUMP=$!
ip netns exec prolink-interop-engine "$ENGINEX_EXPORT_BIN" -root "$MEDIA_ROOT" -ip 10.77.0.1 >"$RUN/logs/enginex-export.log" 2>&1 &
ENGINE=$!
ip netns exec prolink-interop-sim env OPENDECK_RENDERER=sdl SDL_VIDEODRIVER=dummy OPENDECK_LINK_IFACE=eth0 OPENDECK_LINK_SEND=1 OPENDECK_PLAYER=6 OPENDECK_SERVE=1 OPENDECK_SCRIPT='3:play; 6:press=MASTER; 10:press=BEAT_SYNC; 14:press=MASTER; 22:quit' RUST_LOG=info,wgpu=warn,naga=warn,egui=warn xvfb-run -a -s '-screen 0 1024x600x24' timeout 24 "$FREEDJ_BIN" --player 6 --link-send --deck A "$FREEDJ_TRACK" >"$RUN/logs/freedj.log" 2>&1 &
FREEDJ=$!
sleep 3
ip netns exec prolink-interop-py env PYTHONPATH="$PY_ROOT" python3 "$ROOT/tools/prolink-interop/python-peer.py" >"$RUN/logs/python-prodj-link.log" 2>&1 &
PY=$!
ip netns exec prolink-interop-py python3 "$ROOT/tools/prolink-interop/sync-control.py" >"$RUN/logs/sync-control.log" 2>&1 &
SYNC=$!
sleep 24
kill "$SYNC" "$PY" "$FREEDJ" "$ENGINE" 2>/dev/null || true
wait "$SYNC" "$PY" "$FREEDJ" "$ENGINE" 2>/dev/null || true
wait "$TCPDUMP" 2>/dev/null || true
"$ROOT/tools/prolink-interop/lab-net.sh" down
trap - EXIT
