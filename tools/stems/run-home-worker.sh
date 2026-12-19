#!/bin/sh
# Turn this computer (macOS or Linux; Windows: WSL with mirrored networking)
# into the Stems renderer (and optional domain-free Cloudflare Quick Tunnel relay)
# for EngineX OS decks. Decks on the same LAN find it automatically (UDP 17891),
# and --with-tunnel starts a zero-config https://*.trycloudflare.com public relay.
#
#   tools/stems/run-home-worker.sh                        # default: install demucs (htdemucs) and use it
#   tools/stems/run-home-worker.sh --engine auto|torch|mlx # select the neural implementation
#   tools/stems/run-home-worker.sh hpss                   # fast spectral split, numpy + scipy only
#   tools/stems/run-home-worker.sh --with-tunnel [hpss]   # also launch domain-free Cloudflare Quick Tunnel
#
# Needs python3 and the enginex-stemsd binary (in PATH, next to this script, or
# ENGINEX_STEMSD=/path).
# Python packages go into ~/.enginex-stems/venv.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
home_dir=${ENGINEX_STEMS_HOME:-$HOME/.enginex-stems}
venv=$home_dir/venv
with_tunnel=${ENGINEX_WITH_TUNNEL:-0}
backend=""
engine_stems_bin=${ENGINEX_ENGINE_STEMS_BIN:-${ENGINEX_STEMS_OFFICIAL_BIN:-${ENGINEX_NATIVE_STEMS_BIN:-}}}
engine_stems_pkg=${ENGINEX_ENGINE_STEMS_PACKAGE:-${ENGINEX_OFFICIAL_STEMS_PACKAGE:-}}
switch_mode=0

engine=${ENGINEX_STEMS_ENGINE:-${STEMS_DEMUCS_ENGINE:-auto}}
while [ "$#" -gt 0 ]; do
  arg=$1
  shift
  case "$arg" in
    --with-tunnel|--tunnel) with_tunnel=1 ;;
    --switch) switch_mode=1 ;;
    --backend) [ "$#" -gt 0 ] || { echo "missing value for --backend" >&2; exit 2; }; backend=$1; shift ;;
    --backend=*) backend=${arg#*=} ;;
    --engine-stems-bin|--official-bin) [ "$#" -gt 0 ] || { echo "missing value for $arg" >&2; exit 2; }; engine_stems_bin=$1; shift ;;
    --engine-stems-bin=*|--official-bin=*) engine_stems_bin=${arg#*=} ;;
    --engine-stems-package|--from-engine-img|--from-engine-installer|--engine-url)
      [ "$#" -gt 0 ] || { echo "missing value for $arg" >&2; exit 2; }
      engine_stems_pkg=$1; shift ;;
    --engine-stems-package=*|--from-engine-img=*|--from-engine-installer=*|--engine-url=*)
      engine_stems_pkg=${arg#*=} ;;
    --engine)
      [ "$#" -gt 0 ] || { echo "missing value for --engine" >&2; exit 2; }
      engine=$1; shift ;;
    --engine=*) engine=${arg#*=} ;;
    demucs|htdemucs|official|engine|auto|hpss) backend=$arg ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done
backend=${backend:-${ENGINEX_STEMS_BACKEND:-demucs}}
[ "$backend" = official ] && backend=engine
case "$backend" in demucs|htdemucs|engine|auto|hpss) ;; *) echo "invalid Stems backend" >&2; exit 2 ;; esac
if [ "$switch_mode" = 1 ]; then
  saved=
  [ -f "$home_dir/mode.conf" ] && saved=$(cat "$home_dir/mode.conf" 2>/dev/null || true)
  printf '%s\n' '[1] Official Engine DJ Stems (engine)' '[2] HTDemucs Neural (demucs)' '[3] HPSS Lightweight (hpss)'
  printf 'Choose Stems mode [%s]: ' "${saved:-2}"
  IFS= read -r choice || choice=
  [ -n "$choice" ] || choice=${saved:-2}
  case "$choice" in
    1|engine|official) backend=engine ;;
    2|demucs|htdemucs) backend=demucs ;;
    3|hpss) backend=hpss ;;
    *) echo 'invalid Switch Mode selection' >&2; exit 2 ;;
  esac
  mkdir -p "$home_dir"
  printf '%s\n' "$backend" > "$home_dir/mode.conf"
fi
engine=$(printf '%s' "$engine" | tr '[:upper:]' '[:lower:]')
case "$engine" in
  auto|mlx|torch) ;;
  0|off|false|no) engine=torch ;;
  *) echo "expected --engine auto, torch or mlx" >&2; exit 2 ;;
esac
export STEMS_DEMUCS_ENGINE="$engine"

bin=${ENGINEX_STEMSD:-$(command -v enginex-stemsd || echo "$here/enginex-stemsd")}
if [ ! -x "$bin" ] && [ -x "$here/enginex-stemsd" ]; then
  bin="$here/enginex-stemsd"
fi
if [ ! -x "$bin" ]; then
  echo "EngineX OS: enginex-stemsd not found: put the release binary next to this script or build it with 'go build ./cmd/enginex-stemsd'" >&2
  exit 1
fi
[ -x "$venv/bin/python3" ] || python3 -m venv "$venv"
py=$venv/bin/python3
if [ "$backend" = engine ]; then
  "$py" -c 'import numpy' 2>/dev/null || "$py" -m pip install -q numpy
else
  "$py" -c 'import numpy, scipy' 2>/dev/null || "$py" -m pip install -q numpy scipy
fi
# #197: PyAV lets this computer also encode the stems for the deck; without it the deck encodes them as before.
"$py" -c 'import av' 2>/dev/null || "$py" -m pip install -q av || echo "EngineX OS: PyAV unavailable; the deck encodes the stems itself" >&2
if [ "$backend" = engine ]; then
  if [ -n "$engine_stems_pkg" ]; then
    echo "EngineX OS: extracting official Engine Stems processor into $home_dir/official ..." >&2
    if ! engine_bin=$("$py" "$here/worker.py" --extract-official "$engine_stems_pkg" --official-dest "$home_dir/official"); then
      echo 'EngineX OS: failed to extract official Engine Stems processor from the supplied package/URL.' >&2
      exit 1
    fi
    engine_stems_bin=$engine_bin
  fi
  resolve_engine_bin() {
    if [ -n "$engine_stems_bin" ]; then
      "$py" "$here/worker.py" --backend engine --engine-stems-bin "$engine_stems_bin" --print-engine-bin 2>/dev/null
    else
      "$py" "$here/worker.py" --backend engine --print-engine-bin 2>/dev/null
    fi
  }
  if ! engine_bin=$(resolve_engine_bin); then
    if [ -z "$engine_stems_bin" ] && [ "$switch_mode" = 1 ] && [ -t 0 ]; then
      echo 'EngineX OS: no locally installed official Engine DJ Stems processor was found.' >&2
      printf 'Path to official Engine DJ installer/package/.img or official download URL (Enter to cancel): ' >&2
      IFS= read -r pkg_input || pkg_input=
      if [ -n "$pkg_input" ]; then
        if engine_bin=$("$py" "$here/worker.py" --extract-official "$pkg_input" --official-dest "$home_dir/official"); then
          engine_stems_bin=$engine_bin
          engine_bin=$(resolve_engine_bin) || engine_bin=
        else
          engine_bin=
        fi
      fi
    fi
    if [ -z "${engine_bin:-}" ]; then
      echo 'EngineX OS: official Engine Stems processor not found.' >&2
      echo 'Install official Engine DJ Desktop and enable/download Stems, pass --engine-stems-bin <path>, or extract a user-supplied official download/package with --engine-stems-package <path-or-url>.' >&2
      exit 1
    fi
  fi
  engine_stems_bin=$engine_bin
fi
is_apple_silicon=0
if [ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = arm64 ]; then
  is_apple_silicon=1
fi
prepare_mlx() {
  "$py" -c 'import demucs_mlx, mlx' 2>/dev/null || "$py" -m pip install -q demucs-mlx || return 1
  "$py" -c 'from demucs_mlx.api import Separator; Separator(model="htdemucs")'
}
prepare_torch() {
  "$py" -c 'import demucs, torch, julius' 2>/dev/null || "$py" -m pip install -q demucs || return 1
  "$py" -c 'from demucs.pretrained import get_model; get_model("htdemucs")'
}
prepared=
if [ "$backend" != hpss ] && [ "$backend" != engine ]; then
  if [ "$is_apple_silicon" = 1 ] && [ "$engine" != torch ] && prepare_mlx; then
    # Leave auto as auto: a later MLX init failure may use installed Torch.
    prepared=mlx
  elif [ "$engine" = mlx ]; then
    echo "requested MLX HTDemucs could not initialize (requires native Apple Silicon macOS)" >&2; exit 1
  elif prepare_torch; then
    # If an installed-but-broken MLX just failed, do not reselect it in the child.
    prepared=torch; export STEMS_DEMUCS_ENGINE=torch
  elif [ "$backend" = auto ] && [ "$engine" = auto ]; then
    echo "EngineX OS: no usable HTDemucs engine; using hpss" >&2; backend=hpss
  else
    echo "requested HTDemucs engine could not initialize" >&2; exit 1
  fi
fi
if [ -n "$prepared" ]; then
  echo "EngineX OS: HTDemucs engine prepared: $prepared" >&2
fi
if [ "$prepared" = torch ]; then
  # An NVIDIA GPU that PyTorch cannot use means rendering on the CPU: say so.
  if command -v nvidia-smi >/dev/null 2>&1; then
    cuda=$("$py" "$here/worker.py" --cuda-check) || cuda="the CUDA check failed"
    if [ "$cuda" != ok ]; then
      index=$("$py" "$here/worker.py" --torch-index "$(nvidia-smi --query-gpu=compute_cap --format=csv,noheader 2>/dev/null)" | cut -d' ' -f1)
      echo "EngineX OS: WARNING: this computer has an NVIDIA GPU, but PyTorch cannot use it: $cuda" >&2
      echo "EngineX OS: Stems will not use the GPU: they render on the CPU, many times slower, or fail. Fix: $py -m pip install --force-reinstall torch torchaudio --index-url https://download.pytorch.org/whl/$index" >&2
    fi
  fi
fi

relay_bin=${ENGINEX_RELAY:-$(command -v enginex-relay || true)}
if [ -z "$relay_bin" ]; then
  if [ -x "$here/enginex-relay" ]; then
    relay_bin="$here/enginex-relay"
  fi
fi

token_file=""
tunnel_pid=
worker_pid=
stop_children() {
  if [ -n "$worker_pid" ]; then kill "$worker_pid" 2>/dev/null || :; fi
  kill "$tunnel_pid" 2>/dev/null || :
  wait "$tunnel_pid" 2>/dev/null || :
  if [ -n "$worker_pid" ]; then wait "$worker_pid" 2>/dev/null || :; fi
}
if [ "$with_tunnel" = "1" ]; then
  mkdir -p "$home_dir"
  token_file="$home_dir/stems-token"
  if [ ! -s "$token_file" ]; then
    (umask 077 && "$py" -c 'import secrets; print(secrets.token_hex(16))' > "$token_file")
  fi
  chmod 600 "$token_file"
  if [ -n "$relay_bin" ] && [ -x "$relay_bin" ]; then
    echo "EngineX OS: starting enginex-relay with domain-free Cloudflare Quick Tunnel (-public auto)..." >&2
    "$relay_bin" -public auto -stems-target http://127.0.0.1:17890 -stems-token-file "$token_file" -state "$home_dir/relay-state" &
    tunnel_pid=$!
  else
    cf_bin=$(command -v cloudflared || echo "$home_dir/bin/cloudflared")
    if [ ! -x "$cf_bin" ]; then
      mkdir -p "$home_dir/bin"
      arch=$(uname -m)
      case "$(uname -s):$arch" in
        Linux:aarch64|Linux:arm64) cf_asset="cloudflared-linux-arm64" ;;
        Linux:armv*)               cf_asset="cloudflared-linux-arm" ;;
        Linux:x86_64|Linux:amd64)  cf_asset="cloudflared-linux-amd64" ;;
        *)                         cf_asset="" ;;
      esac
      if [ -n "$cf_asset" ]; then
        echo "EngineX OS: downloading $cf_asset for domain-free Quick Tunnel..." >&2
        curl -fsSL "https://github.com/cloudflare/cloudflared/releases/latest/download/$cf_asset" -o "$home_dir/bin/cloudflared" && chmod 755 "$home_dir/bin/cloudflared"
        cf_bin="$home_dir/bin/cloudflared"
      fi
    fi
    if [ -x "$cf_bin" ]; then
      echo "EngineX OS: starting Cloudflare Quick Tunnel for enginex-stemsd (http://127.0.0.1:17890)..." >&2
      echo "EngineX OS: tunnel bearer token stored in $token_file (set this as your deck Relay Password; LAN decks stay zero-config)" >&2
      "$cf_bin" tunnel --no-autoupdate --url http://127.0.0.1:17890 &
      tunnel_pid=$!
    else
      echo "EngineX OS: install cloudflared or enginex-relay to use --with-tunnel on this platform" >&2
      exit 1
    fi
  fi
  trap stop_children EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  trap 'exit 129' HUP
else
  echo "EngineX OS: LAN Stems worker starting (tip: pass --with-tunnel to also launch a domain-free Cloudflare Quick Tunnel)" >&2
fi

# One render at a time on a computer with 8 GB or less: two htdemucs sessions next to other work made an 8 GB Mac
# mini swap and stall a render (#197 round 3). ENGINEX_STEMS_SESSIONS overrides; unknown memory keeps two.
sessions=${ENGINEX_STEMS_SESSIONS:-}
if [ -z "$sessions" ]; then
  mem=$(sysctl -n hw.memsize 2>/dev/null || awk '/^MemTotal:/ {printf "%.0f", $2 * 1024}' /proc/meminfo 2>/dev/null || echo 0)
  sessions=2
  case $mem in ''|0|*[!0-9]*) ;; *) [ "$mem" -gt 9126805504 ] || sessions=1 ;; esac
fi
# A render starts only with this much memory free (enginex-stemsd's default: 2048 MB for htdemucs, 512 for hpss).
# ENGINEX_STEMS_MIN_FREE_MB raises it when the worker's `render:` line shows a larger peak on this computer.
min_free=
case ${ENGINEX_STEMS_MIN_FREE_MB:-} in
  '') ;;
  *[!0-9]*) echo "ENGINEX_STEMS_MIN_FREE_MB must be a whole number of MB" >&2; exit 2 ;;
  *) min_free="-min-free-mb $ENGINEX_STEMS_MIN_FREE_MB" ;;
esac
if [ -n "$tunnel_pid" ]; then
  # Keep the shell alive so the EXIT trap terminates the background tunnel process.
  rc=0
  # shellcheck disable=SC2086 # min_free is a flag and its value, or nothing
  "$bin" -listen 0.0.0.0:17890 -token-file "$token_file" -python "$py" -worker "$here/worker.py" -backend "$backend" -sessions "$sessions" $min_free || rc=$?
  exit "$rc"
fi
# shellcheck disable=SC2086 # min_free is a flag and its value, or nothing
set -- "$bin" -listen 0.0.0.0:17890 -token-file "$token_file" -python "$py" -worker "$here/worker.py" -backend "$backend" -sessions "$sessions"
[ "$backend" = engine ] && set -- "$@" -engine-stems-bin "$engine_stems_bin"
[ -n "$min_free" ] && set -- "$@" $min_free
# With no helper, retain the direct exec. Otherwise keep the shell alive:
# exec discards the EXIT trap, leaving the helper behind when stemsd exits.
[ -n "$tunnel_pid" ] || exec "$@"
"$@" <&0 &
worker_pid=$!
rc=0
wait "$worker_pid" || rc=$?
worker_pid=
exit "$rc"
