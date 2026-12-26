#!/usr/bin/env bash
# Fetch and SHA-256-verify official free vendor DVS control audio into the
# build-host cache (never into the git repo).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MANIFEST="${SCRIPT_DIR}/fixtures.json"
CACHE_DIR="${DVS_FIXTURE_CACHE:-/var/cache/enginex-dvs-fixtures}"
ALLOW_OFFLINE=0

for arg in "$@"; do
    case "$arg" in
        --allow-offline) ALLOW_OFFLINE=1 ;;
        --cache-dir=*) CACHE_DIR="${arg#*=}" ;;
        -h|--help)
            echo "Usage: $0 [--allow-offline] [--cache-dir=DIR]"
            exit 0
            ;;
        *)
            echo "Unknown option: $arg" >&2
            exit 2
            ;;
    esac
done

mkdir -p "$CACHE_DIR"

python3 - "$MANIFEST" "$CACHE_DIR" "$ALLOW_OFFLINE" <<'PYEOF'
import hashlib
import json
import os
import shutil
import subprocess
import sys
import urllib.request
import zipfile

manifest_path, cache_dir, allow_offline_str = sys.argv[1:4]
allow_offline = allow_offline_str == "1"

def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()

def download(url, dest):
    tmp = dest + ".part"
    try:
        if shutil.which("curl"):
            subprocess.run(["curl", "-fsSL", "--retry", "2", "-o", tmp, url], check=True)
        else:
            req = urllib.request.Request(url, headers={"User-Agent": "EngineX-DVS-Fixtures/1.0"})
            with urllib.request.urlopen(req, timeout=60) as resp, open(tmp, "wb") as out:
                shutil.copyfileobj(resp, out)
        os.replace(tmp, dest)
        return True
    except Exception as e:
        if os.path.exists(tmp):
            os.remove(tmp)
        print(f"SKIP/WARN: failed to fetch {url}: {e}", file=sys.stderr)
        return False

with open(manifest_path, "r", encoding="utf-8") as f:
    manifest = json.load(f)

failures = 0
for item in manifest["fixtures"]:
    fid = item["id"]
    url = item["url"]
    audio_path = os.path.join(cache_dir, item["audio_filename"])
    audio_sha = item["audio_sha256"]

    if os.path.isfile(audio_path) and sha256_file(audio_path) == audio_sha:
        print(f"OK (cached): {fid} -> {audio_path}")
        continue

    if item.get("archive_filename"):
        arc_path = os.path.join(cache_dir, item["archive_filename"])
        arc_sha = item["archive_sha256"]
        if not (os.path.isfile(arc_path) and sha256_file(arc_path) == arc_sha):
            print(f"Downloading {fid} from {url} ...")
            if not download(url, arc_path):
                if allow_offline:
                    continue
                failures += 1
                continue
            got = sha256_file(arc_path)
            if got != arc_sha:
                print(f"ERROR: {fid} archive sha256 mismatch: got {got}, want {arc_sha}", file=sys.stderr)
                os.remove(arc_path)
                failures += 1
                continue
        with zipfile.ZipFile(arc_path, "r") as zf:
            member = None
            for name in zf.namelist():
                if os.path.basename(name) == item["audio_filename"]:
                    member = name
                    break
            if not member:
                print(f"ERROR: {item['audio_filename']} not found in {arc_path}", file=sys.stderr)
                failures += 1
                continue
            tmp_audio = audio_path + ".part"
            with zf.open(member) as src, open(tmp_audio, "wb") as dst:
                shutil.copyfileobj(src, dst)
            os.replace(tmp_audio, audio_path)
    else:
        print(f"Downloading {fid} from {url} ...")
        if not download(url, audio_path):
            if allow_offline:
                continue
            failures += 1
            continue

    got_audio = sha256_file(audio_path)
    if got_audio != audio_sha:
        print(f"ERROR: {fid} audio sha256 mismatch: got {got_audio}, want {audio_sha}", file=sys.stderr)
        os.remove(audio_path)
        failures += 1
        continue
    print(f"OK (verified): {fid} -> {audio_path}")

sys.exit(1 if failures else 0)
PYEOF
