#!/bin/sh
# Turn this computer (macOS or Linux; Windows: WSL with mirrored networking)
# into the Stems renderer (and optional domain-free Cloudflare Quick Tunnel relay)
# for EngineX OS decks. Decks on the same LAN find it automatically (UDP 17891),
# and --with-tunnel also serves a unit that is somewhere else, over the internet: it
# shows an address (https://*.trycloudflare.com) and a password for the unit.
#
#   tools/stems/run-home-worker.sh                        # default: install demucs (htdemucs) and use it
#   tools/stems/run-home-worker.sh --engine auto|torch|mlx # select the neural implementation
#   tools/stems/run-home-worker.sh hpss                   # fast spectral split, numpy + scipy only
#   tools/stems/run-home-worker.sh --with-tunnel          # also for a unit that is somewhere else (Cloudflare Quick Tunnel)
#   tools/stems/run-home-worker.sh --high-quality          # also fetch htdemucs_ft (Demucs' four-model bag) so
#                                                          # decks set to Stems quality High can use it
#   tools/stems/run-home-worker.sh --drive /Volumes/STICK  # #576: the Stems of the songs on a drive that is plugged into this
#                                                          # computer, without a deck (drive_stems.py says what else it takes:
#                                                          # --better, --quality, --part 1/2, --join, --list)
# Started by hand with such a drive plugged in and no argument, it asks which of the two it shall do.
#
# Needs python3 and the enginex-stemsd binary (in PATH, next to this script, or
# ENGINEX_STEMSD=/path).
# Python packages go into ~/.enginex-stems/venv.
set -eu
export PIP_DISABLE_PIP_VERSION_CHECK=1
export HF_HUB_VERBOSITY="${HF_HUB_VERBOSITY:-error}" # the place the model comes from asks everybody for an account that nobody needs
here=$(cd "$(dirname "$0")" && pwd)
home_dir=${ENGINEX_STEMS_HOME:-$HOME/.enginex-stems}
venv=$home_dir/venv
with_tunnel=${ENGINEX_WITH_TUNNEL:-0}
backend=""
engine_stems_bin=${ENGINEX_ENGINE_STEMS_BIN:-${ENGINEX_STEMS_OFFICIAL_BIN:-${ENGINEX_NATIVE_STEMS_BIN:-}}}
engine_stems_pkg=${ENGINEX_ENGINE_STEMS_PACKAGE:-${ENGINEX_OFFICIAL_STEMS_PACKAGE:-}}
switch_mode=0
high_quality=${ENGINEX_STEMS_HIGH_QUALITY:-0}
drive=
drive_better=
drive_quality=
drive_part=
drive_playlists=
drive_join=
drive_list=
drive_only=0
given=$#

engine=${ENGINEX_STEMS_ENGINE:-${STEMS_DEMUCS_ENGINE:-auto}}
while [ "$#" -gt 0 ]; do
  arg=$1
  shift
  case "$arg" in
    --with-tunnel|--tunnel) with_tunnel=1 ;;
    --switch) switch_mode=1 ;;
    --high-quality) high_quality=1 ;;
    --drive|--quality|--part|--playlists|--join)
      [ "$#" -gt 0 ] || { echo "missing value for $arg" >&2; exit 2; }
      case "$arg" in --drive) drive=$1 ;; --quality) drive_quality=$1 ;; --part) drive_part=$1 ;; --playlists) drive_playlists=$1 ;; --join) drive_join=$1 ;; esac
      shift ;;
    --better) drive_better=1 ;;
    --list) drive_list=1 ;;
    --drive-only) drive_only=1 ;;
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
if [ -z "$drive" ] && { [ "$drive_only" = 1 ] || { [ -t 0 ] && [ -t 2 ] && { [ "$given" = 0 ] || { [ "$given" = 1 ] && [ "$switch_mode" = 1 ]; }; }; }; }; then
  offer_args=--offer
  [ "$drive_only" = 1 ] && offer_args="--offer --drive-only"
  # #576: somebody sits here. A drive with an Engine library is plugged in: its Stems now, or the decks as always? A line each: --drive, its path,
  # --better, --playlists and their numbers. Nothing without such a drive, or when nobody answers.
  # shellcheck disable=SC2086
  asked=$(python3 "$here/drive_stems.py" $offer_args) || { [ "$?" != 130 ] || exit 130; asked=; } # 130: Ctrl+C, that is the end of all of it
  case $asked in
    --drive*)
      drive=$(printf '%s\n' "$asked" | sed -n 2p)
      drive_playlists=$(printf '%s\n' "$asked" | sed -n '3,$ {/^--playlists$/ {n;p;};}')
      [ -z "$(printf '%s\n' "$asked" | sed -n '3,$ {/^--better$/p;}')" ] || drive_better=1
      switch_mode=0 ;;
  esac
fi
if [ "$drive_only" = 1 ] && [ -z "$drive" ]; then
  exit 0
fi
if [ -n "$drive" ]; then
  case ${backend:-demucs} in
    demucs|htdemucs|auto) backend=demucs ;;
    *) echo "Stems for a drive are made with demucs, not with $backend" >&2; exit 2 ;;
  esac
  with_tunnel=0
elif [ -n "$drive_better$drive_quality$drive_part$drive_playlists$drive_join$drive_list" ]; then
  echo "--better, --quality, --part, --playlists, --join and --list need --drive" >&2; exit 2
fi
backend=${backend:-${ENGINEX_STEMS_BACKEND:-demucs}}
[ "$backend" = official ] && backend=engine
case "$backend" in demucs|htdemucs|engine|auto|hpss) ;; *) echo "invalid Stems backend" >&2; exit 2 ;; esac
if [ "$switch_mode" = 1 ]; then
  saved=
  [ -f "$home_dir/mode.conf" ] && saved=$(cat "$home_dir/mode.conf" 2>/dev/null || true)
  printf '%s\n' '[1] Official Engine DJ Stems (engine)' '[2] HTDemucs Neural (demucs)' '[3] HPSS Lightweight (hpss)' '[4] HTDemucs for a unit that is somewhere else, over the internet'
  printf 'Choose Stems mode [%s]: ' "${saved:-2}"
  IFS= read -r choice || choice=
  [ -n "$choice" ] || choice=${saved:-2}
  case "$choice" in
    1|engine|official) backend=engine ;;
    2|demucs|htdemucs) backend=demucs ;;
    3|hpss) backend=hpss ;;
    4) backend=demucs with_tunnel=1 ;; # for today: the next start does not open it by itself
    *) echo 'invalid Switch Mode selection' >&2; exit 2 ;;
  esac
  mkdir -p "$home_dir"
  [ "$choice" = 4 ] || printf '%s\n' "$backend" > "$home_dir/mode.conf"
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
if [ -z "$drive" ] && [ ! -x "$bin" ]; then
  echo "EngineX OS: enginex-stemsd not found: put the release binary next to this script or build it with 'go build ./cmd/enginex-stemsd'" >&2
  exit 1
fi
# Two windows at once (somebody clicked twice): the second one waits until the first has everything ready. One that was closed in the middle
# left its file behind, and the number in it is nobody's now, or another program's. No mkdir here: that of Ubuntu 26.04 tells two programs at
# the same moment that each of them made the folder.
turn=$home_dir/installing
mkdir -p "$home_dir"
until (set -C; echo $$ > "$turn") 2>/dev/null; do
  owner=$(cat "$turn" 2>/dev/null) || owner=
  case "$owner:$(ps -ww -p "${owner:-0}" -o command= 2>/dev/null)" in
    :*) no_owner=$((${no_owner:-0} + 1)); [ "$no_owner" -lt 5 ] || break ;;
    *run-home-worker*) ;;
    *) rm -f "$turn"; [ -e "$turn" ] || continue; break ;;
  esac
  [ -n "${waits:-}" ] || echo "EngineX OS: another window is getting everything ready; this one waits for it" >&2
  waits=1
  sleep 1
done
# The helper's own Python: made again when it was left half-made, or when the Python it belongs to is gone from this computer.
"$venv/bin/python3" -c 'import pip' 2>/dev/null || { rm -rf "$venv"; python3 -m venv "$venv"; }
py=$venv/bin/python3
# #507: python.org's Python for macOS knows no certificate authority until its "Install Certificates.command" was run once, and until then
# every download of a model fails (CERTIFICATE_VERIFY_FAILED). pip always brings a list of them; a list that Python or the user has is kept.
if [ -z "${SSL_CERT_FILE:-}${SSL_CERT_DIR:-}" ]; then
  ca=$("$py" -c '
import os, ssl
paths = ssl.get_default_verify_paths()
if not paths.cafile and not (paths.capath and os.listdir(paths.capath)):
    try:
        import certifi
    except ImportError:
        from pip._vendor import certifi
    print(certifi.where())' 2>/dev/null) || ca=
  if [ -f "$ca" ]; then
    SSL_CERT_FILE=$ca
    export SSL_CERT_FILE
  fi
fi
add_basics() {
  if [ "$backend" = engine ]; then
    "$py" -c 'import numpy' 2>/dev/null || "$py" -m pip install -q numpy || return 1
  else
    "$py" -c 'import numpy, scipy' 2>/dev/null || "$py" -m pip install -q numpy scipy || return 1
  fi
  # #197: PyAV lets this computer also encode the stems for the deck; without it the deck encodes them as before.
  "$py" -c 'import av' 2>/dev/null || "$py" -m pip install -q av || echo "EngineX OS: PyAV unavailable; the deck encodes the stems itself" >&2
}
first_start() {
  [ -n "${told:-}" ] || echo "EngineX OS: this is the first start: the Stems model and what it needs are fetched now. That can take several minutes." >&2
  told=1
}
# Demucs also asks for two packages that read and write sound files. This helper has PyAV for that and never loads them, and they are
# ready-made for some versions of Python only: with a newer one (3.15 at the end of 2026) pip tried to build them, and the helper could
# not be installed at all. So: Demucs as it is where both are ready-made, else Demucs without the two.
install_torch() {
  ! "$py" -c 'import demucs, torch, julius' 2>/dev/null || return 0
  first_start
  "$py" -m pip install -q demucs --only-binary sphn,lameenc 2>/dev/null || {
    "$py" -m pip install -q torch einops huggingface-hub julius pyyaml safetensors tqdm &&
      "$py" -m pip install -q demucs --no-deps
  }
}
# The newest Python is not always one that the model's packages exist for (and PyTorch for an Intel Mac ends with 3.12): another one that
# is installed here may do. What is there stays until the other one is ready.
other_python() { # $1: what has to be in it besides the basics
  "$py" -m pip index versions demucs >/dev/null 2>&1 || { echo "EngineX OS: what the helper needs has to be fetched once, and this computer cannot reach pypi.org now" >&2; return 1; }
  first=$py tried=$("$py" -c 'import sys; print("%d.%d" % sys.version_info[:2])') || return 1
  for v in 3.14 3.13 3.12 3.11 3.10; do
    [ "$v" != "$tried" ] || continue
    "python$v" -c pass 2>/dev/null || continue
    echo "EngineX OS: what the helper needs could not be installed with Python $tried; trying Python $v" >&2
    rm -rf "$venv.new"
    py=$venv.new/bin/python3
    if "python$v" -m venv "$venv.new" && add_basics && ${1:-:}; then
      rm -rf "$venv.old"
      mv "$venv" "$venv.old" && { mv "$venv.new" "$venv" || { mv "$venv.old" "$venv"; return 1; }; }
      rm -rf "$venv.old"
      py=$venv/bin/python3
      return
    fi
  done
  rm -rf "$venv.new"
  py=$first
  echo "EngineX OS: what the helper needs could not be installed; the lines above say why. If they speak of a version or of building something, install Python 3.13 (on an Intel Mac 3.12) from https://www.python.org beside the Python you have, and start this again." >&2
  return 1
}
# What there is to do on a drive is read with Python alone: nothing is fetched for that.
[ -n "$drive_list" ] || add_basics || other_python || exit 1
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
  "$py" -c 'import demucs_mlx, mlx' 2>/dev/null || { first_start; "$py" -m pip install -q demucs-mlx; } || return 1
  "$py" -c 'from demucs_mlx.api import Separator; Separator(model="htdemucs")'
}
prepare_torch() {
  install_torch || other_python install_torch || return 1
  "$py" -c 'from demucs.pretrained import get_model; get_model("htdemucs")'
}
# #507: High Stems quality is htdemucs_ft. Its weights (about 320 MB, 670 MB for demucs-mlx) come from the Demucs project's own download, as
# htdemucs' do, and carry the same terms: the Demucs authors provide the pretrained weights for scientific use, not
# under the code's MIT licence. EngineX never bundles them. They are fetched only when asked for, here, never by a
# deck or during a render; enginex-stemsd offers High once they load offline.
prepare_high() {
  if [ "$1" = mlx ]; then
    # demucs-mlx fetches its ready-made weights (checked against digests in the package) and converts the original
    # checkpoints only when it cannot. A version without that download could only convert, which failed on an M1.
    "$py" -c 'import demucs_mlx.hub' 2>/dev/null || "$py" -m pip install -q --upgrade demucs-mlx || return 1
    "$py" -c 'from demucs_mlx.api import Separator; Separator(model="htdemucs_ft")'
  else
    "$py" -c 'from demucs.pretrained import get_model; get_model("htdemucs_ft")'
  fi
}
prepared=
if [ -z "$drive_list$drive_join" ] && [ "$backend" != hpss ] && [ "$backend" != engine ]; then
  if [ "$is_apple_silicon" = 1 ] && [ "$engine" != torch ] && prepare_mlx; then
    # Leave auto as auto: a later MLX init failure may use installed Torch.
    prepared=mlx
  elif [ "$engine" = mlx ]; then
    if [ "$is_apple_silicon" = 1 ]; then
      echo "requested MLX HTDemucs could not initialize; the lines above say why. A download that failed can be repeated: start this again" >&2
    else
      echo "requested MLX HTDemucs could not initialize (requires native Apple Silicon macOS)" >&2
    fi
    exit 1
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
tunnel_dir=
tunnel_pid=
worker_pid=
# shellcheck disable=SC2317 # invoked by the EXIT trap below
stop_children() {
  if [ -n "$worker_pid" ]; then kill "$worker_pid" 2>/dev/null || :; fi
  kill "$tunnel_pid" 2>/dev/null || :
  wait "$tunnel_pid" 2>/dev/null || :
  if [ -n "$worker_pid" ]; then wait "$worker_pid" 2>/dev/null || :; fi
}
if [ "$with_tunnel" = "1" ]; then
  mkdir -p "$home_dir"
  if [ -n "$relay_bin" ] && [ -x "$relay_bin" ]; then
    token_file="$home_dir/stems-token"
    if [ ! -s "$token_file" ]; then
      (umask 077 && "$py" -c 'import secrets; print(secrets.token_hex(16))' > "$token_file")
    fi
    chmod 600 "$token_file"
    echo "EngineX OS: starting enginex-relay with domain-free Cloudflare Quick Tunnel (-public auto)..." >&2
    "$relay_bin" -public auto -stems-target http://127.0.0.1:17890 -stems-token-file "$token_file" -state "$home_dir/relay-state" &
    tunnel_pid=$!
    trap stop_children EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    trap 'exit 129' HUP
  else
    tunnel_dir=$home_dir # enginex-stemsd opens it itself, says address and password, and lets nobody in without
  fi
elif [ -z "$drive" ]; then
  echo "EngineX OS: LAN Stems worker starting (tip: --with-tunnel also serves a unit that is somewhere else, over the internet)" >&2
fi

if [ "$high_quality" = 1 ] && [ -n "$prepared" ]; then
  if prepare_high "$prepared"; then
    echo "EngineX OS: High Stems quality (htdemucs_ft) is ready" >&2
  else
    echo "EngineX OS: High Stems quality (htdemucs_ft) could not be prepared on $prepared; decks get Standard" >&2
    [ "$prepared" != mlx ] || echo "EngineX OS: to fetch the ready-made model on its own (about 670 MB), run: \"$py\" -m demucs_mlx.hub download htdemucs_ft --output-dir \"${DEMUCS_MLX_CACHE_DIR:-$HOME/.cache/demucs-mlx}\" and start this script again" >&2
  fi
fi
rm -f "$turn" # everything is ready: the next window's turn
if [ -n "$drive" ]; then # #576: this computer alone, for the drive; the decks are not asked
  set -- "$py" "$here/drive_stems.py" --drive "$drive"
  [ -z "$drive_better" ] || set -- "$@" --better
  [ -z "$drive_quality" ] || set -- "$@" --quality "$drive_quality"
  [ -z "$drive_part" ] || set -- "$@" --part "$drive_part"
  [ -z "$drive_playlists" ] || set -- "$@" --playlists "$drive_playlists"
  [ -z "$drive_join" ] || set -- "$@" --join "$drive_join"
  [ -z "$drive_list" ] || set -- "$@" --list
  exec "$@"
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
  *) min_free=$ENGINEX_STEMS_MIN_FREE_MB ;;
esac
set -- "$bin" -listen 0.0.0.0:17890 -token-file "$token_file" -python "$py" -worker "$here/worker.py" -backend "$backend" -sessions "$sessions"
[ "$backend" = engine ] && set -- "$@" -engine-stems-bin "$engine_stems_bin"
[ -n "$min_free" ] && set -- "$@" -min-free-mb "$min_free"
[ -n "$tunnel_dir" ] && set -- "$@" -tunnel "$tunnel_dir"
# With no helper, retain the direct exec. Otherwise keep the shell alive:
# exec discards the EXIT trap, leaving the helper behind when stemsd exits.
[ -n "$tunnel_pid" ] || exec "$@"
"$@" <&0 &
worker_pid=$!
rc=0
wait "$worker_pid" || rc=$?
worker_pid=
exit "$rc"
