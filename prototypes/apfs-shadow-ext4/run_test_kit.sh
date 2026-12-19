#!/bin/bash
# Test kit for the shadow-ext4 prototype: everything in one run, on any Linux with ext4, loop and
# dm-linear (as root). Nothing is installed into the system and the fixture images are opened read-only.
#   1. on a Mac:   bash make_macos_fixture.sh <fixture dir>      (apfs-fixture.img, apfs-encrypted.img, expected.json)
#   2. on Linux:   sudo bash run_test_kit.sh <fixture dir>
# Needs: python3, cc, libext2fs headers (e2fslibs-dev / libext2fs-dev), e2fsprogs, dmsetup, losetup.
# Exit status 0 only if every step passes; the last line is "TEST KIT: PASS" or "TEST KIT: FAIL".
set -uo pipefail
HERE=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
FIX=$(readlink -f "${1:?usage: run_test_kit.sh <fixture dir>}")
export SHADOW_WORK=${SHADOW_WORK:-${TMPDIR:-/tmp}/shadow-apfs-kit}
K=$SHADOW_WORK.files; rm -rf "$K"; mkdir -p "$K"
fail=0
step() { printf '\n##### %s\n' "$*"; }
echo "kernel $(uname -r) on $(uname -m); fixture $FIX"
for f in apfs-fixture.img apfs-encrypted.img expected.json; do [ -s "$FIX/$f" ] || { echo "missing $FIX/$f"; exit 2; }; done

step "1. fixture digests (expected.json)"
python3 -I - "$FIX" <<'PY' || fail=1
import hashlib, json, sys
d = sys.argv[1]; bad = 0
for name, want in json.load(open(f"{d}/expected.json"))["images"].items():
    h = hashlib.sha256()
    with open(f"{d}/{name}", "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""): h.update(b)
    ok = h.hexdigest() == want; bad += not ok
    print(f"{'PASS' if ok else 'FAIL'}: {name} {h.hexdigest()}")
sys.exit(bad)
PY

step "2. reader: checkpoint, checksums, skip counts, refusals (test_reader.py)"
python3 -I "$HERE/test_reader.py" "$FIX" || fail=1

step "3. kernel path: each served file through shadow ext4 + dm-linear, read-only"
# The reader writes each expected file (already checked against its SHA-256) and its extent plan.
python3 -I - "$HERE" "$FIX" "$K" <<'PY' || fail=1
import hashlib, json, sys
sys.path.insert(0, sys.argv[1]); import apfs_extents as ax
fix, out = sys.argv[2], sys.argv[3]
want = json.load(open(f"{fix}/expected.json"))["files"]
img, info = ax.scan(f"{fix}/apfs-fixture.img", log=lambda *_: None)
for n, f in enumerate(x for x in info["files"] if x["path"] in want):
    data = ax.file_bytes(img, f)
    assert hashlib.sha256(data).hexdigest() == want[f["path"]], f["path"]
    open(f"{out}/{n}.src", "wb").write(data)
    json.dump({"file_size": f["file_size"], "extents": f["extents"], "path": f["path"]}, open(f"{out}/{n}.json", "w"))
PY
out=""
for plan in "$K"/*.json; do
    [ -e "$plan" ] || { echo "FAIL: the reader produced no plans"; fail=1; break; }
    path=$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["path"])' "$plan")
    if out=$(bash "$HERE/assemble_shadow.sh" "$FIX/apfs-fixture.img" "${plan%.json}.src" "$plan" 2>&1) && echo "$out" | grep -q '^PASS'; then
        echo "PASS: $path ($(echo "$out" | sed -n 's/.*served through \(.*\)/\1/p'))"
    else
        echo "FAIL: $path"; echo "$out" | tail -15 | sed 's/^/    /'; fail=1
    fi
done
echo "$out" | grep -E "write to|unchanged|group metadata" | sed 's/^/  last run: /'

step "4. no leftovers"
if dmsetup info shadow >/dev/null 2>&1 || losetup -a | grep -q "$SHADOW_WORK"; then echo "FAIL: mapper or loop device left behind"; fail=1; else echo "PASS: no mapper or loop device left"; fi
rm -rf "$K" "$SHADOW_WORK"
echo; [ "$fail" = 0 ] && echo "TEST KIT: PASS" || echo "TEST KIT: FAIL"
exit "$fail"
