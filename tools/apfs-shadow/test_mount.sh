#!/bin/bash
# End-to-end test of cmd/apfs-shadow on a real kernel (as root; ext4, loop, dm-linear):
#   sudo bash tools/apfs-shadow/test_mount.sh <fixture dir>
# The fixture comes from make_macos_fixture.sh on a Mac. The images are opened read-only and their
# digests are checked again at the end. Needs go, python3, dmsetup, losetup, e2fsprogs.
# Exit status 0 only if every check passes; the last line is "APFS SHADOW: PASS" or "APFS SHADOW: FAIL".
set -uo pipefail
HERE=$(cd "$(dirname "$(readlink -f "$0")")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
FIX=$(readlink -f "${1:?usage: test_mount.sh <fixture dir>}")
W=$(mktemp -d "${TMPDIR:-/tmp}/apfs-shadow-test.XXXXXX"); BIN=$W/apfs-shadow; MNT=$W/mnt; META=$W/meta
mkdir -p "$MNT" "$W/mnt2" "$META"
fail=0
ASLIMIT_KB=${ASLIMIT_KB:-1048576}   # what the edisksd hook gives the driver (APFS_SHADOW_AS_LIMIT_BYTES)
ok()   { echo "PASS: $*"; }
bad()  { echo "FAIL: $*"; fail=1; }
check() { local what=$1; shift; if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi; }
refused() { local what=$1; shift; if "$@" >/dev/null 2>&1; then bad "$what succeeded"; else ok "$what refused"; fi; }
step() { printf '\n##### %s\n' "$*"; }
ours() { for n in /sys/block/dm-*/dm/name; do [ -e "$n" ] && grep -l '^enginex-apfs-' "$n"; done 2>/dev/null | wc -l; }
loops() { losetup -a | grep -v "^${SRCLOOP:-none}:" | grep -c -e "$FIX" -e "$W" -e '(deleted)' || true; }
wait_for() { local n=0; until "$@" >/dev/null 2>&1; do n=$((n+1)); [ $n -gt 100 ] && return 1; sleep 0.1; done; }
mounted() { mountpoint -q "$1"; }
clean() { [ "$(ours)" = 0 ] && [ "$(loops)" = 0 ]; }
start() { # <source> <mountpoint> [flags...]: run the driver in the background, wait for the mount
    local src=$1 mnt=$2; shift 2
    "$BIN" mount --meta-dir "$META" --status "$W/status.json" "$@" "$src" "$mnt" 2>"$W/driver.log" & DRV=$!
    wait_for mounted "$mnt" || { bad "mount of $src: $(cat "$W/driver.log")"; return 1; }
}
cleanup() {
    for m in "$MNT" "$W/mnt2"; do mountpoint -q "$m" && umount -l "$m"; done
    dmsetup remove -f shadowsrc 2>/dev/null; [ -n "${SRCLOOP:-}" ] && losetup -d "$SRCLOOP" 2>/dev/null
    rm -rf "$W"
}
trap cleanup EXIT
if ! command -v dmsetup >/dev/null; then
    [ -f /.dockerenv ] || { echo "need dmsetup" >&2; exit 2; }
    apt-get update -qq && apt-get install -y -qq dmsetup >/dev/null 2>&1
fi
echo "kernel $(uname -r) on $(uname -m); fixture $FIX"
for f in apfs-tree.img apfs-encrypted.img apfs-two-volumes.img expected.json; do [ -s "$FIX/$f" ] || { echo "missing $FIX/$f"; exit 2; }; done
(cd "$REPO" && CGO_ENABLED=0 go build -o "$BIN" ./cmd/apfs-shadow) || { echo "build failed"; exit 2; }
IMG=$FIX/apfs-tree.img; SHA0=$(sha256sum < "$IMG")

step "1. the whole tree, read through the kernel"
start "$IMG" "$MNT" && {
cat "$W/driver.log"
python3 -I - "$FIX/expected.json" "$MNT" <<'PY' || fail=1
import hashlib, json, os, sys
want = json.load(open(sys.argv[1])); mnt = sys.argv[2]; bad = 0; seen = set()
def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""): h.update(b)
    return h.hexdigest()
for root, dirs, files in os.walk(mnt):
    for n in dirs + files:
        rel = os.path.relpath(os.path.join(root, n), mnt)
        if not rel.startswith("."): seen.add(rel)
for rel, w in want["entries"].items():
    p = os.path.join(mnt, rel)
    try: st = os.lstat(p)
    except OSError as e: print(f"FAIL: {rel!r}: {e}"); bad += 1; continue
    if w["type"] == "dir":
        ok = os.path.isdir(p) and st.st_mtime_ns == w["mtime_ns"]
    else:
        ok = st.st_size == w["size"] and st.st_nlink == w["nlink"] and st.st_mtime_ns == w["mtime_ns"] and sha(p) == w["sha256"]
    if not ok: print(f"FAIL: {rel!r}: size {st.st_size} links {st.st_nlink} mtime {st.st_mtime_ns}"); bad += 1
extra = seen - set(want["entries"]); missing = set(want["entries"]) - seen
if extra or missing: print(f"FAIL: extra {sorted(extra)[:5]} missing {sorted(missing)[:5]}"); bad += 1
a, b = os.stat(f"{mnt}/Music/track-02.wav"), os.stat(f"{mnt}/Music/Sets/hardlink-to-track-02.wav")
if a.st_ino != b.st_ino: print("FAIL: the hard link has its own inode"); bad += 1
s = os.stat(f"{mnt}/Music/sparse.bin")
if s.st_blocks * 512 > 1 << 20: print(f"FAIL: the sparse file occupies {s.st_blocks * 512} bytes"); bad += 1
files = sum(1 for w in want["entries"].values() if w["type"] == "file")
print(f"{'FAIL' if bad else 'PASS'}: {files} files byte-exact with size, links and mtime (ns); {len(want['entries']) - files} directories; hard link, sparse file, clone, Unicode names")
sys.exit(1 if bad else 0)
PY
python3 -I -c 'import json,sys; s=json.load(open(sys.argv[1])); w=json.load(open(sys.argv[2]))["skipped"]; ok=s["skipped"]["decmpfs"]==w["decmpfs"] and s["skipped"]["symlink"]==w["symlink"]; print(("PASS" if ok else "FAIL")+": skipped and counted:", s["skipped"]); sys.exit(not ok)' "$W/status.json" "$FIX/expected.json" || fail=1
[ ! -e "$MNT/Notes/compressed-inline.txt" ] && [ ! -e "$MNT/Music/symlink-to-track-01.wav" ] && ok "compressed files and the symlink are not served" || bad "a skipped entry is visible"

step "2. read-only at every layer"
DM=/dev/$(basename "$(dirname "$(dirname "$(grep -l '^enginex-apfs-' /sys/block/dm-*/dm/name | head -1)")")")
refused "write to a file" sh -c "echo x > '$MNT/Music/track-01.wav'"
refused "create a file" sh -c "echo x > '$MNT/new.bin'"
refused "delete a file" rm -f "$MNT/Empty File.txt"
refused "remount read-write" mount -o remount,rw "$MNT"
refused "write to the mapper" dd if=/dev/zero of="$DM" bs=4096 count=1 seek=200 oflag=direct conv=notrunc status=none
for l in $(losetup -a | grep -e "$FIX" -e '(deleted)' | cut -d: -f1); do
    refused "write to $l" dd if=/dev/zero of="$l" bs=4096 count=1 seek=200 oflag=direct conv=notrunc status=none
done
grep -q " $MNT ext4 ro,nosuid,nodev,noatime" /proc/mounts && ok "mounted ro,nosuid,nodev,noatime" || bad "mount options: $(grep " $MNT " /proc/mounts)"
check "e2fsck finds the mounted file system consistent" sh -c "e2fsck -fn '$DM' 2>&1 | grep -q 'Pass 5' && ! e2fsck -fn '$DM' 2>&1 | grep -q -i -e 'fix?' -e 'error'"

step "3. Eject: unmount, the driver exits, nothing is left"
umount "$MNT"; wait "$DRV"; rc=$?
[ $rc = 0 ] && ok "the driver exited 0 after the unmount" || bad "driver exit status $rc"
wait_for clean && ok "no mapper, no loop device" || bad "left: $(ours) mapper(s), $(loops) loop(s)"
[ -z "$(ls -A "$META")" ] && ok "no metadata image left in the metadata directory" || bad "left in $META: $(ls -A "$META")"
"$BIN" mount --meta-dir "$META" --no-wait "$IMG" "$MNT" 2>/dev/null && umount "$MNT"
grep -q '"scan_ms"' "$META/last-mount.json" 2>/dev/null && [ "$(ls -A "$META")" = last-mount.json ] && ok "the mount report is the only file in the metadata directory" || bad "metadata directory: $(ls -A "$META")"
"$BIN" mount --meta-dir "$META" "$FIX/apfs-encrypted.img" "$MNT" 2>/dev/null
grep -q '"refused":true' "$META/last-mount.json" && ok "a refusal is reported: $(cat "$META/last-mount.json")" || bad "no refusal report"
rm -f "$META/last-mount.json"
}

step "4. Eject refused while a file is open; lazy detach frees everything on the last close"
start "$IMG" "$MNT" && {
exec 9< "$MNT/Music/fragmented.wav"
refused "unmount with a file open" umount "$MNT"
kill -0 "$DRV" 2>/dev/null && mounted "$MNT" && ok "mount and driver are intact after the refused Eject" || bad "the refused Eject changed something"
umount -l "$MNT"; wait "$DRV"
[ "$(ours)" = 1 ] && ok "after a lazy detach the mapper stays while the file is open" || bad "$(ours) mapper(s) after the lazy detach"
check "the open file still reads" sh -c 'head -c 4096 <&9 | wc -c | grep -q 4096'
exec 9<&-
wait_for clean && ok "closing the file removed the mapper and the loop devices" || bad "left: $(ours) mapper(s), $(loops) loop(s)"
}

step "5. the driver is killed: the mount keeps working and still cleans up"
start "$IMG" "$MNT" && {
kill -9 "$DRV"; wait "$DRV" 2>/dev/null
check "a file reads after the driver was killed" cmp -s "$MNT/Music/track-02.wav" "$MNT/Music/Sets/hardlink-to-track-02.wav"
umount "$MNT"
wait_for clean && ok "unmount after the kill left no mapper and no loop device" || bad "left: $(ours) mapper(s), $(loops) loop(s)"
}

step "6. the stick is pulled (its device starts failing every read)"
SRCLOOP=$(losetup --show -rf "$IMG"); SECT=$(blockdev --getsz "$SRCLOOP")
dmsetup create shadowsrc --readonly --table "0 $SECT linear $SRCLOOP 0"; dmsetup mknodes shadowsrc
SRC=/dev/mapper/shadowsrc
start "$SRC" "$MNT" && {
ok "a block device with a GPT is served ($(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["mapper"])' "$W/status.json"))"
check "a file reads before the pull" sh -c "sha256sum '$MNT/Music/track-02.wav'"
exec 9< "$MNT/Music/fragmented.wav"
dmsetup suspend shadowsrc; dmsetup load shadowsrc --table "0 $SECT error"; dmsetup resume shadowsrc
echo 3 > /proc/sys/vm/drop_caches
refused "reading file data from the pulled stick" sh -c "cat '$MNT/Music/track-01.wav' > /dev/null"
check "the directory tree still lists (it lives in the metadata image)" ls "$MNT/Music"
umount -l "$MNT"; wait "$DRV"; exec 9<&-
wait_for clean && ok "lazy detach of the pulled stick left no mapper and no loop device" || bad "left: $(ours) mapper(s), $(loops) loop(s)"
}
# the stick is plugged in again: same device, a fresh mount, no reuse of the old mapper
dmsetup suspend shadowsrc; dmsetup load shadowsrc --readonly --table "0 $SECT linear $SRCLOOP 0"; dmsetup resume shadowsrc
start "$SRC" "$MNT" && {
check "the re-plugged stick mounts again and reads" sh -c "sha256sum '$MNT/Music/track-01.wav'"
umount "$MNT"; wait "$DRV"
}

step "7. a mapper left by a crash does not block the next mount"
MM=$(stat -L -c '%Hr-%Lr' "$SRC" 2>/dev/null || python3 -I -c 'import os,sys; s=os.stat(sys.argv[1]); print(f"{os.major(s.st_rdev)}-{os.minor(s.st_rdev)}")' "$SRC")
dmsetup create "enginex-apfs-$MM" --table "0 8 error"
start "$SRC" "$MNT" && { ok "mounted over a stale mapper of the same name"; umount "$MNT"; wait "$DRV"; }
dmsetup create enginex-apfs-stale --table "0 8 error"
"$BIN" cleanup | grep -q "removed enginex-apfs-stale" && wait_for clean && ok "cleanup removed the unused mapper" || bad "cleanup left $(ours) mapper(s)"
dmsetup remove shadowsrc; losetup -d "$SRCLOOP"; SRCLOOP=

step "8. volumes the driver refuses leave nothing behind"
for img in apfs-encrypted.img apfs-two-volumes.img apfs-snapshot.img; do
    [ -s "$FIX/$img" ] || { echo "   ($img is not in the fixture)"; continue; }
    "$BIN" mount --meta-dir "$META" "$FIX/$img" "$MNT" 2>"$W/refuse.log"; rc=$?
    [ $rc = 3 ] && ! mounted "$MNT" && clean && ok "$img: $(cat "$W/refuse.log")" || bad "$img: exit $rc, $(cat "$W/refuse.log")"
done
"$BIN" mount --meta-dir "$META" --timeout 1ns "$IMG" "$MNT" 2>"$W/refuse.log"; rc=$?
[ $rc = 1 ] && ! mounted "$MNT" && clean && ok "over the time budget: $(cat "$W/refuse.log")" || bad "timeout: exit $rc"
"$BIN" mount --meta-dir "$META" --reserve-mib 100000000 "$IMG" "$MNT" 2>"$W/refuse.log"; rc=$?
[ $rc = 1 ] && ! mounted "$MNT" && clean && ok "below the space reserve: $(cat "$W/refuse.log")" || bad "reserve: exit $rc"
head -c 1048576 /dev/urandom > "$W/garbage.img"
"$BIN" mount --meta-dir "$META" "$W/garbage.img" "$MNT" 2>"$W/refuse.log"; rc=$?
[ $rc = 3 ] && clean && ok "not APFS: $(cat "$W/refuse.log")" || bad "garbage: exit $rc"

step "9. two sticks at once, under the hook's limits ($((ASLIMIT_KB >> 10)) MiB of address space, 1 MiB of stack)"
cp --sparse=always "$IMG" "$W/second.img"
( ulimit -v $ASLIMIT_KB; ulimit -s 1024; exec "$BIN" mount --meta-dir "$META" "$IMG" "$MNT" 2>"$W/d1.log" ) & D1=$!
( ulimit -v $ASLIMIT_KB; ulimit -s 1024; exec "$BIN" mount --meta-dir "$META" "$W/second.img" "$W/mnt2" 2>"$W/d2.log" ) & D2=$!
if wait_for mounted "$MNT" && wait_for mounted "$W/mnt2"; then
    check "both volumes read at the same time" cmp -s "$MNT/Music/fragmented.wav" "$W/mnt2/Music/fragmented.wav"
    [ "$(ours)" = 2 ] && ok "two mappers, one per stick" || bad "$(ours) mapper(s) for two sticks"
    umount "$MNT"; wait "$D1"
    check "the second stick is unaffected by the first one's Eject" sh -c "sha256sum '$W/mnt2/Music/track-01.wav'"
    umount "$W/mnt2"; wait "$D2"
else bad "two mounts: $(cat "$W/d1.log" "$W/d2.log")"; fi
wait_for clean && ok "no mapper, no loop device" || bad "left: $(ours) mapper(s), $(loops) loop(s)"

step "10. the fixture images are unchanged"
[ "$(sha256sum < "$IMG")" = "$SHA0" ] && ok "apfs-tree.img has the digest it had before the test" || bad "apfs-tree.img changed"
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
echo; [ "$fail" = 0 ] && echo "APFS SHADOW: PASS" || echo "APFS SHADOW: FAIL"
exit "$fail"
