#!/bin/sh
# Install or upgrade the renderer, preserving its existing token.
set -eu
staging=${1:?path to staged release}
shift || true
mode=hpss
engine_bin=
engine_pkg=
high_quality=0
while [ "$#" -gt 0 ]; do
 case "$1" in
  --stems) mode=${2:?missing --stems value}; shift 2 ;;
  --engine-stems-bin|--official-bin) engine_bin=${2:?missing $1 value}; shift 2 ;;
  --high-quality) high_quality=1; shift ;;
  --engine-stems-sqsh|--engine-stems-package|--from-engine-img|--engine-url) engine_pkg=${2:?missing $1 value}; shift 2 ;;
  hpss|demucs|auto|engine|official) mode=$1; shift ;;
  *) echo "Unknown install-backend argument: $1" >&2; exit 2 ;;
 esac
done
[ "$mode" = official ] && mode=engine
requested_mode=$mode
case "$mode" in
 hpss|demucs|auto|engine) ;;
 *) echo "Invalid Stems backend '$mode'; expected hpss, demucs, auto, engine or official" >&2; exit 2 ;;
esac
HERE=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
# shellcheck source=deploy/relay-host/migrate.sh
. "$HERE/../relay-host/migrate.sh"
test -f "$staging/enginex-stemsd"
test -f "$staging/worker.py"
test -f "$staging/enginex-stemsd.service"
/usr/bin/python3 -c 'import numpy; assert numpy.__version__'
migrate_stems
install -d -m 755 /opt/enginex-stems
install -m 755 "$staging/enginex-stemsd" /opt/enginex-stems/enginex-stemsd
install -m 644 "$staging/worker.py" /opt/enginex-stems/worker.py
# #197: Engine's stems encode on this host when a deck asks; without it (or PyAV) the deck encodes as before.
[ ! -f "$staging/engine_aac.py" ] || install -m 644 "$staging/engine_aac.py" /opt/enginex-stems/engine_aac.py
# #548: whole songs that a unit hands out from a list; without it the service only makes pieces while a song plays.
[ ! -f "$staging/drive_stems.py" ] || install -m 644 "$staging/drive_stems.py" /opt/enginex-stems/drive_stems.py
[ ! -f "$staging/official.py" ] || install -m 644 "$staging/official.py" /opt/enginex-stems/official.py
install -d -m 700 /etc/enginex-stems
/usr/bin/python3 - <<'PY'
import os,secrets
path='/etc/enginex-stems/token'
if not os.path.exists(path):
 fd=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
 with os.fdopen(fd,'w') as f:f.write(secrets.token_hex(32)+'\n')
PY
install -m 644 "$staging/enginex-stemsd.service" /etc/systemd/system/enginex-stemsd.service

# The base unit and system Python are sufficient for HPSS on small hosts.
dropin=/etc/systemd/system/enginex-stemsd.service.d/50-demucs.conf
engine_dropin=/etc/systemd/system/enginex-stemsd.service.d/50-engine.conf
venv=/opt/enginex-stems/venv
worker=/opt/enginex-stems/worker.py
gpu=no
if [ "$mode" = engine ]; then
 test -f /opt/enginex-stems/official.py || { echo 'Engine mode requires official.py in staging directory' >&2; exit 1; }
 rm -f "$dropin"
 mkdir -p /opt/enginex-stems/engine-native/bin
 if [ -n "$engine_pkg" ]; then
  /usr/bin/python3 /opt/enginex-stems/official.py --extract "$engine_pkg" --dest /opt/enginex-stems/engine-native/bin >/dev/null
 elif [ -n "$engine_bin" ]; then
  /usr/bin/python3 /opt/enginex-stems/official.py --extract "$engine_bin" --dest /opt/enginex-stems/engine-native/bin >/dev/null
 else
  [ -x /opt/enginex-stems/engine-native/bin/stems-processor ] || { echo 'Engine mode requires --engine-stems-bin, --engine-stems-sqsh / --engine-stems-package, or an existing /opt/enginex-stems/engine-native installation' >&2; exit 1; }
 fi
 chmod -R a+rX /opt/enginex-stems/engine-native
 apt-get install -y -qq python3-venv
 [ -x "$venv/bin/python3" ] || python3 -m venv "$venv"
 "$venv/bin/python3" -m pip install -q numpy
 "$venv/bin/python3" -m pip install -q av || echo 'PyAV unavailable; decks encode stems themselves' >&2
fi
if [ "$mode" = engine ]; then
 mkdir -p "$(dirname "$engine_dropin")"
 cpu_threads=${ENGINEX_ENGINE_STEMS_THREADS:-1}
 case "$cpu_threads" in ''|*[!0-9]*) cpu_threads=1 ;; esac
 [ "$cpu_threads" -lt 1 ] && cpu_threads=1
 [ "$cpu_threads" -gt 8 ] && cpu_threads=8
 {
  cat <<UNIT
[Service]
ExecStart=
ExecStart=/opt/enginex-stems/enginex-stemsd -listen 127.0.0.1:6596 -token-file %d/token -worker /opt/enginex-stems/worker.py -python /opt/enginex-stems/venv/bin/python3 -backend engine -engine-stems-bin /opt/enginex-stems/engine-native/bin/stems-processor
Environment=ENGINEX_ENGINE_STEMS_BIN=/opt/enginex-stems/engine-native/bin/stems-processor
Environment=ENGINEX_ENGINE_STEMS_THREADS=$cpu_threads
TimeoutStartSec=5min
TasksMax=128
UNIT
 } > "$staging/50-engine.conf"
 install -m 644 "$staging/50-engine.conf" "$engine_dropin"
elif [ "$mode" != hpss ]; then
 if command -v nvidia-smi >/dev/null && devices=$(nvidia-smi -L 2>/dev/null) &&
    printf '%s\n' "$devices" | grep -q '^GPU [0-9]'; then
  gpu=yes
 fi
 if [ "$mode" = auto ]; then
  mode=hpss
  # MemTotal is in KiB; allow space for the OS and one Demucs session.
  if [ "$gpu" = yes ] || awk '/^MemTotal:/ {ok = ($2 >= 8*1024*1024)} END {exit !ok}' /proc/meminfo; then
   mode=demucs
  fi
 fi
fi
if [ "$mode" = demucs ]; then
 apt-get install -y -qq python3-venv
 [ -x "$venv/bin/python3" ] || python3 -m venv "$venv"
 py=$venv/bin/python3
 # Debian 12's bundled pip 23.0.1 rejects typing_extensions wheel metadata against PyTorch's index.
 "$py" -m pip install -q --upgrade pip || :
 indexes=cpu
 if [ "$gpu" = yes ]; then
  caps=$(nvidia-smi --query-gpu=compute_cap --format=csv,noheader 2>/dev/null) || caps=
  indexes=$(/usr/bin/python3 "$worker" --torch-index "$caps")
 fi
 # Prefer an already installed compatible wheel set, including a cu124 fallback.
 installed=$(cat "$venv/.torch-index" 2>/dev/null || :)
 case " $indexes " in
  *" $installed "*) indexes="$installed $indexes" ;;
 esac
 [ "$gpu" = no ] || indexes="$indexes cpu"
 for index in $indexes; do
  set --
  [ "$index" = "$installed" ] || set -- --force-reinstall
  if "$py" -m pip install "$@" --index-url "https://download.pytorch.org/whl/$index" torch torchaudio; then
   printf '%s\n' "$index" > "$venv/.torch-index"
   break
  fi
  index=
 done
 failure=
 if [ -z "${index:-}" ]; then
  failure='Could not install PyTorch wheels for Stems'
 # demucs 4.1+ depends on sphn, which has no linux/arm64 wheel on PyPI and fails compiling audiopus_sys
 # under CMake 4; PIP_ONLY_BINARY=sphn keeps demucs 4.1+ where wheels exist and lets pip resolve 4.0.1 elsewhere.
 # worker.py imports numpy and scipy inside the isolated venv (avoiding apt/pip BLAS conflicts on Debian 12).
 elif ! PIP_ONLY_BINARY=sphn "$py" -m pip install demucs || ! "$py" -m pip install numpy scipy; then
  failure='Could not install Demucs for Stems'
 fi
 # #197: PyAV lets this host also encode the stems for the deck; without it the deck encodes them as before.
 [ -n "$failure" ] || "$py" -m pip install av || echo 'PyAV unavailable; decks encode the stems themselves' >&2
 if [ -n "$failure" ]; then
  if [ "$requested_mode" != auto ]; then
   echo "$failure" >&2
   exit 1
  fi
  echo "$failure; falling back to HPSS" >&2
  mode=hpss
 fi
fi
if [ "$mode" = demucs ]; then
 rm -f "$engine_dropin"
 mkdir -p "$(dirname "$dropin")"
 cpu_threads=1
 if command -v getconf >/dev/null 2>&1; then
  cpu_threads=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)
 elif command -v nproc >/dev/null 2>&1; then
  cpu_threads=$(nproc 2>/dev/null || echo 1)
 fi
 case "$cpu_threads" in
  ''|*[!0-9]*) cpu_threads=1 ;;
 esac
 [ "$cpu_threads" -lt 1 ] && cpu_threads=1
 [ "$cpu_threads" -gt 8 ] && cpu_threads=8
 {
  cat <<'UNIT'
[Service]
ExecStart=
ExecStart=/opt/enginex-stems/enginex-stemsd -listen 127.0.0.1:6596 -token-file %d/token -worker /opt/enginex-stems/worker.py -python /opt/enginex-stems/venv/bin/python3 -backend demucs
StateDirectory=enginex-stems
Environment=TORCH_HOME=/var/lib/enginex-stems/cache
Environment=HF_HOME=/var/lib/enginex-stems/cache
ReadWritePaths=-/var/lib/enginex-stems/cache
ExecStartPre=/opt/enginex-stems/venv/bin/python3 -c 'from demucs.pretrained import get_model; get_model("htdemucs")'
ExecStartPre=-/bin/sh -c 'status=$$(/opt/enginex-stems/venv/bin/python3 /opt/enginex-stems/worker.py --cuda-check) || status="the CUDA check failed"; echo "Stems CUDA: $$status"'
TimeoutStartSec=5min
MemoryMax=8G
TasksMax=128
CPUQuota=800%
UNIT
  if [ "$high_quality" = 1 ]; then
   # #507: High Stems quality (htdemucs_ft, Demucs' four-model bag; same source and terms as htdemucs), cached like
   # htdemucs. Not fatal: without it the service still starts and offers Standard only.
   printf '%s\n' "ExecStartPre=-/opt/enginex-stems/venv/bin/python3 -c 'from demucs.pretrained import get_model; get_model(\"htdemucs_ft\")'"
  fi
  if [ "$index" = cpu ]; then
   printf 'Environment=STEMS_TORCH_THREADS=%s\n' "$cpu_threads"
  fi
  if [ "$index" != cpu ]; then
   # DeviceAllow accepts globs in character device classes, not /dev paths.
   cat <<'UNIT'
PrivateDevices=no
DevicePolicy=closed
DeviceAllow=char-nvidia* rw
SupplementaryGroups=video render
UNIT
  fi
 } > "$staging/50-demucs.conf"
 install -m 644 "$staging/50-demucs.conf" "$dropin"
elif [ "$mode" != engine ]; then
 rm -f "$dropin" "$engine_dropin"
 rmdir "$(dirname "$dropin")" 2>/dev/null || :
fi

systemd-analyze verify /etc/systemd/system/enginex-stemsd.service
systemctl daemon-reload
systemctl enable --now enginex-stemsd.service
systemctl restart enginex-stemsd.service
systemctl is-enabled enginex-stemsd.service
systemctl is-active enginex-stemsd.service
/usr/bin/python3 - "$mode" <<'PY'
import json, sys
from pathlib import Path
import urllib.request
p=Path('/etc/enginex-stems/token')
r=urllib.request.Request('http://127.0.0.1:6596/healthz',headers={'Authorization':'Bearer '+p.read_text().strip()})
import time
for attempt in range(20):
 try:
  body=urllib.request.urlopen(r,timeout=10).read().decode(); break
 except OSError:
  if attempt == 19: raise
  time.sleep(0.1)
print(body)
backend=json.loads(body).get('backend', 'unknown')
if sys.argv[1] == 'demucs' and backend != 'htdemucs':
 raise SystemExit('Expected the htdemucs backend, but /healthz reported '+backend)
if sys.argv[1] == 'engine' and backend != 'engine':
 raise SystemExit('Expected the engine backend, but /healthz reported '+backend)
print('Stems backend: '+backend)
PY
if [ "$mode" = demucs ]; then
 invocation=$(systemctl show -p InvocationID --value enginex-stemsd.service)
 cuda=$(journalctl --no-pager -o cat "_SYSTEMD_INVOCATION_ID=$invocation" | awk '/^Stems CUDA: / {line=$0} END {print line}')
 echo "${cuda:-Stems CUDA: service did not report a result}"
elif [ "$mode" = engine ]; then
 echo 'Stems CUDA: not used by Official Engine'
else
 echo 'Stems CUDA: not used by HPSS'
fi
