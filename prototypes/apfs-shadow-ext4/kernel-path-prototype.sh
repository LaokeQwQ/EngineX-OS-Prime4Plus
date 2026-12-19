#!/bin/bash
# Prototype for AZ04 "shadow ext4": prove the kernel accepts an ext4 whose file data blocks
# live on a SEPARATE block device (stand-in for the APFS stick), stitched in by dm-linear,
# mounted read-only. No FUSE, no custom module — only ext4 + loop + dm-linear, all present on AZ04.
set -euo pipefail
BS=4096
W=/work/tmp/shadow-proto; rm -rf "$W"; mkdir -p "$W"; cd "$W"
NBLK=16384                 # 64 MiB fs
P=16000                    # physical ext4 block the file's extent will point at (near the tail)
SPLIT_B=$((8192 * BS))     # dm-linear boundary: 32 MiB. meta in front, data (incl. block P) behind.
MARK="SHADOW-EXT4-AZ04-PROOF"
fail() { echo "FAIL: $*" >&2; cleanup; exit 1; }
cleanup() {
  mountpoint -q mnt && umount mnt || true
  dmsetup remove shadow 2>/dev/null || true
  [ -n "${LM:-}" ] && losetup -d "$LM" 2>/dev/null || true
  [ -n "${LD:-}" ] && losetup -d "$LD" 2>/dev/null || true
}
trap cleanup EXIT
mkdir -p mnt

echo "== tooling"
command -v mke2fs debugfs losetup dmsetup >/dev/null || fail "missing e2fsprogs/util-linux/dmsetup"
echo "kernel: $(uname -r)  (Docker Desktop VM kernel; AZ04 is 6.18.45-imb — see note)"

echo "== 1. build a plain ext4 image (no journal/resize_inode/metadata_csum so raw extent edits are clean)"
truncate -s $((NBLK * BS)) combined.img
mke2fs -q -t ext4 -b $BS -O ^has_journal,^resize_inode,^metadata_csum,^64bit combined.img >/dev/null

echo "== 2. place the 'file data' at physical block $P as if it were content already on the APFS stick"
# a full block of recognizable content; mke2fs never wrote here, the ext4 inode will just point at it
python3 -I - "$P" "$BS" "$MARK" <<'PY'
import sys
P, BS, mark = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3].encode()
blk = (mark + b" ") * (BS // (len(mark) + 1) + 1)
blk = blk[:BS-1] + b"\n"
with open("combined.img", "r+b") as f:
    f.seek(P * BS); f.write(blk)
PY

echo "== 3. craft an inode whose single extent points at block $P (debugfs, no data copied)"
# seed a normal 1-block file to get an extent-mapped inode + a root dir entry, then repoint its extent.
head -c $BS /dev/zero > seed.bin
debugfs -w -R "write seed.bin shadowfile" combined.img >/dev/null 2>&1 || fail "debugfs write"
# ext4 inline extent layout in i_block[0..5]:
#   block[0]=eh_magic|eh_entries<<16 (0xF30A | 1<<16); block[1]=eh_max(4); block[2]=eh_generation(0)
#   block[3]=ee_block(0); block[4]=ee_len(1)|ee_start_hi<<16; block[5]=ee_start_lo(P)
debugfs -w combined.img >/dev/null 2>&1 <<EOF || fail "debugfs sif"
sif shadowfile block[0] 0x0001F30A
sif shadowfile block[1] 0x00000004
sif shadowfile block[2] 0x00000000
sif shadowfile block[3] 0x00000000
sif shadowfile block[4] 0x00000001
sif shadowfile block[5] $P
sif shadowfile size $BS
sif shadowfile blocks 8
EOF

echo "== 4a. sanity: mount the single combined image RO, read the file"
LM=$(losetup --show -rf combined.img)
mount -o ro "$LM" mnt || fail "mount combined (single image)"
got=$(head -c ${#MARK} mnt/shadowfile || true)
[ "$got" = "$MARK" ] || fail "single-image read mismatch: '$got'"
echo "   OK: read '$got' from block $P via the ext4 inode"
umount mnt; losetup -d "$LM"; LM=

echo "== 4b. the real topology: split into [meta][data] on two devices, glue with dm-linear, mount RO"
# meta.img = eMMC/data side (ext4 metadata + directory); data.img = the APFS stick side (file bytes).
dd if=combined.img of=meta.img bs=$BS count=$((SPLIT_B / BS)) status=none
dd if=combined.img of=data.img bs=$BS skip=$((SPLIT_B / BS)) status=none
LM=$(losetup --show -rf meta.img)
LD=$(losetup --show -rf data.img)
meta_sectors=$((SPLIT_B / 512))
data_sectors=$(( (NBLK * BS - SPLIT_B) / 512 ))
dmsetup create shadow --table "0 $meta_sectors linear $LM 0
$meta_sectors $data_sectors linear $LD 0" || fail "dmsetup create"
dmsetup mknodes shadow || true   # no udev in the container: create /dev/mapper/shadow by hand
DMDEV=/dev/mapper/shadow
[ -b "$DMDEV" ] || DMDEV=$(readlink -f "/dev/$(dmsetup info -c --noheadings -o blkdevname shadow)")
mount -o ro "$DMDEV" mnt || fail "mount dm-linear shadow ($DMDEV)"
got=$(head -c ${#MARK} mnt/shadowfile || true)
[ "$got" = "$MARK" ] || fail "dm-linear read mismatch: '$got'"
echo "   OK: read '$got' through dm-linear — file bytes came from data.img (the 'APFS stick'),"
echo "       metadata from meta.img (the 'eMMC /data'), kernel mounted it as ordinary ext4 RO"

echo "== 5. confirm RO is enforced (write must fail)"
if echo x > mnt/shadowfile 2>/dev/null; then fail "RO not enforced — write succeeded"; fi
echo "   OK: write refused (read-only)"

cleanup; trap - EXIT
echo
echo "PASS: shadow-ext4 kernel path works — ext4 inode extents can reference a second block device,"
echo "      glued by dm-linear, mounted read-only, read correctly, with zero data copied."
