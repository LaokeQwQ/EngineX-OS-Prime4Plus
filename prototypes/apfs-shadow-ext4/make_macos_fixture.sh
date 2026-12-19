#!/bin/bash
# Build the APFS test fixture ON macOS, with macOS's own tools, on blank disk images:
#   <out>/apfs-fixture.img      GPT disk as `diskutil partitionDisk` lays it out: EFI partition, then APFS.
#                               Generated audio, one fragmented file, two decmpfs-compressed files.
#   <out>/apfs-encrypted.img    a disk whose only APFS volume is encrypted (the reader must refuse it).
#   <out>/expected.json         SHA-256 of every file the reader must serve, the skip counts, image digests.
# The images are attached blank disk images, not physical media: nothing but the two images is written.
#   usage: make_macos_fixture.sh <out dir>
set -euo pipefail
OUT=$(mkdir -p "$1" && cd "$1" && pwd); W=$(mktemp -d); VOL=SHADOWFIX
detach() { for d in ${DEVS:-}; do hdiutil detach -quiet "$d" 2>/dev/null || true; done; rm -rf "$W"; }
trap detach EXIT
blank() { # <size> <name> -> prints the device of a blank attached image
    hdiutil create -quiet -size "$1" -layout NONE -type SPARSE "$W/$2"
    hdiutil attach -nomount "$W/$2.sparseimage" 2>/dev/null | awk 'NR==1{print $1}'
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
mkdir -p "$M/Music" "$M/Notes" "$W/src/Music" "$W/src/Notes"
wav 60 1 "$W/src/Music/track-01.wav"; wav 20 2 "$W/src/Music/track-02.wav"; wav 150 3 "$W/src/Music/fragmented.wav"
python3 -I -c 'import sys; open(sys.argv[1],"w").write("shadow ext4 fixture: a small compressible note\n" * 400)' "$W/src/Notes/compressed-inline.txt"
python3 -I -c 'import sys; open(sys.argv[1],"w").write("".join(f"line {i}: the quick brown fox jumps over the lazy dog\n" for i in range(60000)))' "$W/src/Notes/compressed-fork.txt"
cp "$W/src/Music/track-01.wav" "$W/src/Music/track-02.wav" "$M/Music/"
ditto --hfsCompression "$W/src/Notes" "$M/Notes"
echo "== fragment: write the big file in 1 MiB pieces, interleaved with a decoy file, syncing each piece"
mkdir "$M/fill"
python3 -I - "$W/src/Music/fragmented.wav" "$M/Music/fragmented.wav" "$M/fill/decoy" <<'PY'
import fcntl, os, sys
src, dst, decoy = sys.argv[1:]
with open(src, "rb") as s, open(dst, "wb") as d, open(decoy, "wb") as x:
    for piece in iter(lambda: s.read(1 << 20), b""):
        d.write(piece); d.flush(); fcntl.fcntl(d.fileno(), fcntl.F_FULLFSYNC)
        x.write(b"\xa5" * (256 << 10)); x.flush(); fcntl.fcntl(x.fileno(), fcntl.F_FULLFSYNC)
PY
rm -rf "$M/fill"; sync
ls -lO "$M/Notes" | sed 's/^/   /'
hdiutil detach -quiet "$D"; DEVS=
hdiutil convert -quiet "$W/main.sparseimage" -format UDTO -o "$W/main" && mv "$W/main.cdr" "$OUT/apfs-fixture.img"

echo "== encrypted image: the only volume of the container is encrypted"
D=$(blank 300m enc); DEVS="$D"
diskutil partitionDisk "$D" GPT APFS PLAIN 100% >/dev/null
C=$(diskutil list "$D" | sed -n 's/.*Container \(disk[0-9]*\).*/\1/p')
diskutil apfs deleteVolume "${C}s1" >/dev/null
diskutil apfs addVolume "$C" APFS SHADOWENC -passphrase "fixture-passphrase" >/dev/null
cp "$W/src/Music/track-02.wav" /Volumes/SHADOWENC/; sync
hdiutil detach -quiet "$D"; DEVS=
hdiutil convert -quiet "$W/enc.sparseimage" -format UDTO -o "$W/enc" && mv "$W/enc.cdr" "$OUT/apfs-encrypted.img"

python3 -I - "$W/src" "$OUT" <<'PY'
import hashlib, json, os, sys
src, out = sys.argv[1], sys.argv[2]
def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""): h.update(b)
    return h.hexdigest()
files = {f"Music/{n}": sha(f"{src}/Music/{n}") for n in sorted(os.listdir(f"{src}/Music"))}
json.dump({"files": files, "skipped": {"decmpfs": 2, "encrypted": 0}, "min_extents": {"Music/fragmented.wav": 4},
           "images": {n: sha(f"{out}/{n}") for n in ("apfs-fixture.img", "apfs-encrypted.img")}},
          open(f"{out}/expected.json", "w"), indent=2)
print(open(f"{out}/expected.json").read())
PY
