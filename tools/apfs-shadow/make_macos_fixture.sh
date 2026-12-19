#!/bin/bash
# Build the APFS test fixture for tools/apfs-shadow ON macOS, with macOS's own tools, on blank disk images:
#   <out>/apfs-tree.img        GPT disk as `diskutil partitionDisk` lays it out: EFI partition, then APFS.
#                              A directory tree with generated audio, a fragmented file, Unicode names
#                              (Cyrillic, NFC and NFD), an empty file and directory, a hard link, a clone,
#                              a sparse file, a symlink and two decmpfs-compressed files.
#   <out>/apfs-encrypted.img   a disk whose only APFS volume is encrypted        (must be refused)
#   <out>/apfs-two-volumes.img a container with two volumes                      (must be refused)
#   <out>/apfs-snapshot.img    a volume with a snapshot, when macOS lets us make one (must be refused)
#   <out>/expected.json        every entry the driver must serve (type, size, SHA-256, mtime, links),
#                              the skip counts and the image digests.
# The images are attached blank disk images, not physical media: nothing but the images is written.
#   usage: make_macos_fixture.sh <out dir>
set -euo pipefail
OUT=$(mkdir -p "$1" && cd "$1" && pwd); W=$(mktemp -d); VOL=SHADOWFIX
detach() { for d in ${DEVS:-}; do hdiutil detach -quiet "$d" 2>/dev/null || true; done; rm -rf "$W"; }
trap detach EXIT
blank() { # <size> <name> -> prints the device of a blank attached image
    hdiutil create -quiet -size "$1" -layout NONE -type SPARSE "$W/$2"
    hdiutil attach -nomount "$W/$2.sparseimage" 2>/dev/null | awk 'NR==1{print $1}'
}
finish() { # <device> <name> <out image>
    hdiutil detach -quiet "$1"; DEVS=
    hdiutil convert -quiet "$W/$2.sparseimage" -format UDTO -o "$W/$2" && mv "$W/$2.cdr" "$OUT/$3"
}
wav() { # <seconds> <seed> <file>: deterministic stereo 44.1 kHz sweep
    python3 -I - "$@" <<'PY'
import math, struct, sys, wave
secs, seed, out = float(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
w = wave.open(out, "wb"); w.setnchannels(2); w.setsampwidth(2); w.setframerate(44100)
n = int(secs * 44100); buf = bytearray()
for i in range(n):
    t = i / 44100; f = 110 * seed + 40 * t
    l = int(12000 * math.sin(2 * math.pi * f * t)); r = int(12000 * math.sin(2 * math.pi * (f * 1.5) * t + seed))
    buf += struct.pack("<hh", l, r)
w.writeframes(bytes(buf)); w.close()
PY
}

echo "== main image: blank 2200 MiB disk, partitioned by diskutil (it adds the EFI partition itself)"
D=$(blank 2200m main); DEVS="$D"
diskutil partitionDisk "$D" GPT APFS "$VOL" 100% >/dev/null
diskutil list "$D" | sed -n 3,6p
M=/Volumes/$VOL; mdutil -i off "$M" >/dev/null 2>&1 || true
S=$W/src; mkdir -p "$S/Music" "$S/Notes"
wav 60 1 "$S/Music/track-01.wav"; wav 20 2 "$S/Music/track-02.wav"; wav 150 3 "$S/Music/fragmented.wav"; wav 5 4 "$S/small.wav"
python3 -I -c 'import sys; open(sys.argv[1],"w").write("shadow ext4 fixture: a small compressible note\n" * 400)' "$S/Notes/compressed-inline.txt"
python3 -I -c 'import sys; open(sys.argv[1],"w").write("".join(f"line {i}: the quick brown fox jumps over the lazy dog\n" for i in range(60000)))' "$S/Notes/compressed-fork.txt"
mkdir -p "$M/Music" "$M/Notes"
cp "$S/Music/track-01.wav" "$S/Music/track-02.wav" "$M/Music/"
ditto --hfsCompression "$S/Notes" "$M/Notes"
echo "== fragment: write the big file in 1 MiB pieces, interleaved with a decoy file, syncing each piece"
mkdir "$M/fill"
python3 -I - "$S/Music/fragmented.wav" "$M/Music/fragmented.wav" "$M/fill/decoy" <<'PY'
import fcntl, os, sys
src, dst, decoy = sys.argv[1:]
with open(src, "rb") as s, open(dst, "wb") as d, open(decoy, "wb") as x:
    for piece in iter(lambda: s.read(1 << 20), b""):
        d.write(piece); d.flush(); fcntl.fcntl(d.fileno(), fcntl.F_FULLFSYNC)
        x.write(b"\xa5" * (256 << 10)); x.flush(); fcntl.fcntl(x.fileno(), fcntl.F_FULLFSYNC)
PY
rm -rf "$M/fill"
echo "== tree: nested directories, Unicode names, empty entries, hard link, clone, sparse file, symlink"
# Python writes the names so that their bytes (NFC or NFD) are exactly the ones recorded in expected.json.
python3 -I - "$M" "$S/small.wav" "$W/tree.json" <<'PY'
import json, os, shutil, subprocess, sys, unicodedata
m, small, out = sys.argv[1:]
nfc = unicodedata.normalize("NFC", "Café Olé"); nfd = unicodedata.normalize("NFD", "Café Olé")
assert nfc != nfd
dirs = ["Engine Library/Database2", "Music/Sets/2026/Deep/Deeper/Deepest", "Музыка/Сеты", f"Unicode/nfc/{nfc}",
        f"Unicode/nfd/{nfd}", "Empty Dir", "Many"]
for d in dirs: os.makedirs(f"{m}/{d}")
files = ["Engine Library/Database2/m.db", "Music/Sets/2026/Deep/Deeper/Deepest/bottom.wav", "Музыка/Сеты/трек №1.wav",
         f"Unicode/nfc/{nfc}/{nfc}.wav", f"Unicode/nfd/{nfd}/{nfd}.wav", "Unicode/emoji 🎧 mix.wav",
         "Music/name with  two spaces & symbols #1 (live) [2026].wav", "Music/" + "L" * 251 + ".wav"]
for f in files: shutil.copyfile(small, f"{m}/{f}")
for i in range(300): open(f"{m}/Many/file-{i:04d}.txt", "w").write(f"entry {i}\n" * (i % 7 + 1))
open(f"{m}/Empty File.txt", "w").close()
os.link(f"{m}/Music/track-02.wav", f"{m}/Music/Sets/hardlink-to-track-02.wav")
subprocess.run(["cp", "-c", f"{m}/Music/track-01.wav", f"{m}/Music/Sets/clone-of-track-01.wav"], check=True)
os.symlink("track-01.wav", f"{m}/Music/symlink-to-track-01.wav")
with open(f"{m}/Music/sparse.bin", "wb") as f:           # data, a 64 MiB hole, data
    f.write(b"head" * 4096); f.seek(64 << 20); f.write(b"tail" * 4096)
# fixed modification times, with nanoseconds, on a file and a directory
os.utime(f"{m}/Music/track-01.wav", ns=(1_700_000_000_123_456_789, 1_700_000_000_123_456_789))
os.utime(f"{m}/Музыка/Сеты/трек №1.wav", ns=(1_500_000_000_000_000_001, 1_500_000_000_000_000_001))
os.utime(f"{m}/Empty Dir", ns=(1_600_000_000_500_000_000, 1_600_000_000_500_000_000))
json.dump({"symlinks": 1}, open(out, "w"))
PY
sync
echo "== expected.json is read back from the mounted volume, before it is detached"
python3 -I - "$M" "$W/expected-tree.json" <<'PY'
import hashlib, json, os, stat, sys
m, out = sys.argv[1:]
def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""): h.update(b)
    return h.hexdigest()
entries = {}; skipped = {"decmpfs": 0, "symlink": 0}
for root, dirnames, filenames in os.walk(m):
    dirnames[:] = [d for d in dirnames if not d.startswith(".")]
    for n in dirnames + filenames:
        if n.startswith("."): continue                   # .fseventsd, .Spotlight-V100, .DS_Store
        p = os.path.join(root, n); rel = os.path.relpath(p, m); st = os.lstat(p)
        if stat.S_ISLNK(st.st_mode): skipped["symlink"] += 1; continue
        if getattr(st, "st_flags", 0) & 0x20: skipped["decmpfs"] += 1; continue      # UF_COMPRESSED
        if stat.S_ISDIR(st.st_mode): entries[rel] = {"type": "dir", "mtime_ns": st.st_mtime_ns}
        else: entries[rel] = {"type": "file", "size": st.st_size, "sha256": sha(p), "mtime_ns": st.st_mtime_ns, "nlink": st.st_nlink}
json.dump({"entries": entries, "skipped": skipped}, open(out, "w"), ensure_ascii=False)
PY
finish "$D" main apfs-tree.img

echo "== encrypted image: the only volume of the container is encrypted"
D=$(blank 300m enc); DEVS="$D"
diskutil partitionDisk "$D" GPT APFS PLAIN 100% >/dev/null
C=$(diskutil list "$D" | sed -n 's/.*Container \(disk[0-9]*\).*/\1/p')
diskutil apfs deleteVolume "${C}s1" >/dev/null
diskutil apfs addVolume "$C" APFS SHADOWENC -passphrase "fixture-passphrase" >/dev/null
cp "$S/Music/track-02.wav" /Volumes/SHADOWENC/; sync
finish "$D" enc apfs-encrypted.img

echo "== two-volume image"
D=$(blank 1200m two); DEVS="$D"
diskutil partitionDisk "$D" GPT APFS SHADOWONE 100% >/dev/null
C=$(diskutil list "$D" | sed -n 's/.*Container \(disk[0-9]*\).*/\1/p')
diskutil apfs addVolume "$C" APFS SHADOWTWO >/dev/null
cp "$S/small.wav" /Volumes/SHADOWONE/; cp "$S/small.wav" /Volumes/SHADOWTWO/; sync
finish "$D" two apfs-two-volumes.img

echo "== snapshot image (skipped when this macOS cannot snapshot a removable volume)"
D=$(blank 300m snap); DEVS="$D"
diskutil partitionDisk "$D" GPT APFS SHADOWSNAP 100% >/dev/null
cp "$S/small.wav" /Volumes/SHADOWSNAP/; sync
if tmutil localsnapshot /Volumes/SHADOWSNAP >/dev/null 2>&1 && diskutil apfs listSnapshots /Volumes/SHADOWSNAP 2>/dev/null | grep -q "Snapshot"; then
    cp "$S/small.wav" /Volumes/SHADOWSNAP/after-snapshot.wav; sync
    finish "$D" snap apfs-snapshot.img
else
    echo "   no snapshot made; apfs-snapshot.img is left out"; hdiutil detach -quiet "$D"; DEVS=
fi

python3 -I - "$W/expected-tree.json" "$OUT" <<'PY'
import hashlib, json, os, sys
tree, out = sys.argv[1:]
def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""): h.update(b)
    return h.hexdigest()
exp = json.load(open(tree))
exp["min_extents"] = {"Music/fragmented.wav": 4}
exp["images"] = {n: sha(f"{out}/{n}") for n in ("apfs-tree.img", "apfs-encrypted.img", "apfs-two-volumes.img", "apfs-snapshot.img")
                 if os.path.exists(f"{out}/{n}")}
json.dump(exp, open(f"{out}/expected.json", "w"), indent=1, ensure_ascii=False, sort_keys=True)
print(f"{len(exp['entries'])} entries, skipped {exp['skipped']}, images {list(exp['images'])}")
PY
