#!/bin/bash
# Final prototype step (as root on Linux, e.g. in the tools/buildhost container): build a shadow ext4 whose file data
# blocks point at a real APFS file's physical extents, glue [meta][raw-apfs-image] with dm-linear,
# mount read-only, and confirm the file reads back byte-identical to the macOS original.
# Fragmented files get a real ext4 extent tree via libext2fs (apfs_shadow_mkfs), not a <=4 inline hack.
#   usage: assemble_shadow.sh [<raw.img> <track.src> <plan.json> [<materialize>]]   (defaults to .fixture/*)
# Hybrid: <materialize> is a file whose bytes are copied into the metadata region instead of being
# referenced. That is how a driver would serve the files it cannot reference (decmpfs-compressed ones,
# after decompressing them): same file system, same mount, data on /data instead of on the stick.
set -euo pipefail
BS=4096
HERE=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
FIX=$HERE/.fixture
RAW=$(readlink -f "${1:-$FIX/raw.img}"); SRC=$(readlink -f "${2:-$FIX/track.src}"); PLAN=$(readlink -f "${3:-$FIX/plan.json}")
MAT=${4:+$(readlink -f "$4")}
W=${SHADOW_WORK:-${TMPDIR:-/tmp}/shadow-apfs}; rm -rf "$W"; mkdir -p "$W"/mnt; cd "$W"
# Missing tools are installed only inside the throwaway build container, never on a real host.
if ! command -v dmsetup >/dev/null || [ ! -f /usr/include/ext2fs/ext2fs.h ]; then
  [ -f /.dockerenv ] || { echo "need dmsetup and the libext2fs headers (Debian: dmsetup e2fslibs-dev)" >&2; exit 2; }
  apt-get update -qq && apt-get install -y -qq dmsetup e2fslibs-dev >/dev/null 2>&1
fi

echo "== compile the libext2fs shadow builder (extent-tree capable)"
cc -O2 -o apfs_shadow_mkfs "$HERE/apfs_shadow_mkfs.c" -lext2fs -lcom_err

META=$((32 * 1024 * 1024))                 # front region for ext4 metadata (stand-in for eMMC /data)
RAWSZ=$(stat -c %s "$RAW")
# ext4 drops a short last block group, and the kernel rejects extents past the end of the file system.
# So the device is padded to whole 128 MiB block groups; the pad maps to the sparse tail of meta.img.
GROUP=$((8 * BS * BS))
TOTAL=$(( (META + RAWSZ + GROUP - 1) / GROUP * GROUP ))
PAD=$((TOTAL - META - RAWSZ))
NEXT=$(python3 -c "import json;print(len(json.load(open('$PLAN'))['extents']))")
echo "kernel: $(uname -r)   META=$META raw=$RAWSZ total=$TOTAL   file extents=$NEXT"

echo "== build the ext4 metadata image (front holds all read metadata; later groups land in the raw region)"
truncate -s "$TOTAL" meta.img
# Every block group's bitmaps and inode table must sit in the front region: the kernel refuses an extent
# that overlaps group metadata ("system zone"), and a group that starts inside the APFS region would
# otherwise keep its metadata there. flex_bg + packed_meta_blocks packs them at the start, and
# sparse_super2 with no backups removes the superblock copies from later groups.
NGROUPS=$((TOTAL / GROUP)); FLEX=16; while [ "$FLEX" -lt "$NGROUPS" ]; do FLEX=$((FLEX * 2)); done
mke2fs -q -t ext4 -b $BS -O ^has_journal,^resize_inode,flex_bg,sparse_super2,^metadata_csum,^64bit \
    -E num_backup_sb=0,packed_meta_blocks=1,lazy_itable_init=0 -G "$FLEX" -N 256 -I 256 meta.img >/dev/null
HIGH=$(dumpe2fs meta.img 2>/dev/null | grep -Eo '(bitmap at|table at|superblock at|descriptors at) [0-9]+(-[0-9]+)?' | grep -Eo '[0-9]+$' | sort -n | tail -1)
[ -n "$HIGH" ] && [ "$HIGH" -lt $((META/BS)) ] || { echo "FAIL: group metadata reaches block $HIGH, outside the front region"; exit 1; }
echo "   $NGROUPS block group(s); all group metadata ends at block $HIGH < $((META/BS))"

echo "== map the APFS physical extents into the shadow inode (device-block coordinates)"
python3 -I - "$PLAN" "$META" "$BS" > map.txt <<'PY'
import json, sys
plan = json.load(open(sys.argv[1])); META = int(sys.argv[2]); BS = int(sys.argv[3])
for e in plan["extents"]:
    assert (META + e["abs_byte_offset"]) % BS == 0, "extent not block-aligned"
    lblk = e["logical"] // BS
    dblk = (META + e["abs_byte_offset"]) // BS     # device block in the assembled dm-linear device
    nblk = (e["length"] + BS - 1) // BS
    print(lblk, dblk, nblk)
PY
SIZE=$(python3 -c "import json;print(json.load(open('$PLAN'))['file_size'])")
./apfs_shadow_mkfs meta.img track.bin "$SIZE" $((META/BS)) $(( (META + RAWSZ) / BS )) < map.txt

if [ -n "$MAT" ]; then
  echo "== hybrid: copy one file into the metadata region (stand-in for a decompressed decmpfs file)"
  debugfs -w -R "write $MAT copied.bin" meta.img >/dev/null 2>&1
  LAST=$(debugfs -R "blocks copied.bin" meta.img 2>/dev/null | tr ' ' '\n' | grep -E '^[0-9]+$' | sort -n | tail -1)
  [ -n "$LAST" ] && [ "$LAST" -lt $((META/BS)) ] || { echo "FAIL: copied file has a block outside the metadata region ($LAST)"; exit 1; }
  echo "   copied.bin: $(stat -c %s "$MAT") bytes, highest block $LAST < $((META/BS)) (metadata region)"
fi

echo "== glue [meta][raw-apfs] with dm-linear, mount RO (read-only loops, read-only mapper, read-only mount)"
RAW_SHA=$(sha256sum < "$RAW"); META_SHA=$(sha256sum < meta.img)
LM=$(losetup --show -rf meta.img)
LR=$(losetup --show -rf "$RAW")
cleanup(){ mountpoint -q mnt && umount mnt||true; dmsetup remove shadow 2>/dev/null||true; losetup -d "$LM" 2>/dev/null||true; losetup -d "$LR" 2>/dev/null||true; }
trap cleanup EXIT
dmsetup create shadow --readonly --table "0 $((META/512)) linear $LM 0
$((META/512)) $((RAWSZ/512)) linear $LR 0$( [ "$PAD" -gt 0 ] && printf '\n%s %s linear %s %s' $(( (META+RAWSZ)/512 )) $((PAD/512)) "$LM" $(( (META+RAWSZ)/512 )) )"
dmsetup mknodes shadow || true
DM=/dev/mapper/shadow; [ -b "$DM" ] || DM=$(readlink -f "/dev/$(dmsetup info -c --noheadings -o blkdevname shadow)")
mount -o ro "$DM" mnt

# A write that succeeds at any layer fails the test; so does a backing image whose digest changed.
must_fail() { # <what> <command...>
  local what=$1; shift
  if "$@" 2>/dev/null; then echo "FAIL: write to $what succeeded"; exit 1; fi
  echo "   write to $what refused"
}

echo "== verify: the shadow file reads back byte-identical to the macOS APFS original"
if cmp -s mnt/track.bin "$SRC"; then
  echo "   sha shadow: $(sha256sum < mnt/track.bin | cut -c1-16)   origin: $(sha256sum < "$SRC" | cut -c1-16)"
  echo "   size: $(stat -c %s mnt/track.bin) bytes, served through $NEXT APFS extent(s)"
  must_fail "the shadow file" sh -c 'echo x > mnt/track.bin'
  must_fail "a new file in the mount" sh -c 'echo x > mnt/new.bin'
  must_fail "a remount read-write" mount -o remount,rw mnt
  must_fail "the mapper device" dd if=/dev/zero of="$DM" bs=4096 count=1 seek=$((META/BS + 100)) oflag=direct conv=notrunc status=none
  must_fail "the APFS loop device" dd if=/dev/zero of="$LR" bs=4096 count=1 seek=100 oflag=direct conv=notrunc status=none
  must_fail "the metadata loop device" dd if=/dev/zero of="$LM" bs=4096 count=1 seek=100 oflag=direct conv=notrunc status=none
  if [ -n "$MAT" ]; then
    cmp -s mnt/copied.bin "$MAT" || { echo "FAIL: copied file differs"; exit 1; }
    echo "   hybrid: copied.bin reads back byte-identical next to the referenced file"
  fi
  umount mnt; dmsetup remove shadow; losetup -d "$LM" "$LR"; sync
  [ "$(sha256sum < "$RAW")" = "$RAW_SHA" ] || { echo "FAIL: the APFS image changed"; exit 1; }
  [ "$(sha256sum < meta.img)" = "$META_SHA" ] || { echo "FAIL: the metadata image changed"; exit 1; }
  echo "   backing images unchanged after unmount (SHA-256 of the APFS image and of the metadata image)"
  echo; echo "PASS: APFS file served read-only via shadow ext4 + dm-linear, byte-exact, zero data copied."
else
  echo "FAIL: content mismatch"; exit 1
fi
