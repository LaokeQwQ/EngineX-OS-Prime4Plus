# APFS read-only on AZ04 via a "shadow ext4" (prototype)

AZ04 decks (PRIME 4 G2 / SYSTEM ONE, kernel `6.18.45-imb`) cannot read APFS the way the other
models do. Their kernel has **no FUSE** (`# CONFIG_FUSE_FS is not set`), so neither `apfs-fuse`
nor `lklfuse` can mount anything. A custom `fuse.ko` cannot be loaded either: the kernel enforces
`CONFIG_SECURITY_LOADPIN_ENFORCE` + `LOADPIN_VERITY`, so modules load only from the signed rootfs
or trusted dm-verity roots. Rebuilding the kernel is blocked one level up: a signed boot chain
(Rockchip OTP fuses → SPL/U-Boot FIT signed `sha256,rsa2048` with keys `denon-1`/`rane-1` →
`bootm`-verified `kernel.fit`), whose keys are inMusic's. See the APFS memory note for the full
teardown.

Every userspace→kernel filesystem bridge is also compiled out: no FUSE, CUSE, NBD, 9p, NFS/CIFS,
virtio-blk, iSCSI, RBD. The only surfaces the kernel accepts are **real block devices and real
filesystems** — and `loop` + device-mapper (`dm-linear`) are present.

## The idea

Serve an APFS stick's files through an ordinary **read-only ext4** that the AZ04 kernel already
trusts, without copying data:

1. A userspace tool reads the APFS file tree and each file's **physical extents** (phys block + length).
2. It writes a small **ext4 metadata image** (directories + inodes) onto `/data` (eMMC). The inodes'
   extents point at high block numbers.
3. `dm-linear` concatenates `[ext4-metadata-image][the APFS stick partition]`. The inode extents are
   offset so they land exactly on the APFS file data inside the second region.
4. The kernel mounts the dm device as a normal ext4, read-only. Engine reads it like any other stick.
   Only a few MB of metadata live on `/data`; the audio bytes are never copied.

This works because APFS and ext4 both use 4096-byte blocks, and uncompressed APFS file extents are
block-aligned — they map 1:1 onto ext4 extents.

## What the prototype proves (all PASS in the `tools/buildhost` container)

- **`kernel-path-prototype.sh`** — the risky kernel behaviour in isolation: an ext4 inode whose extent
  points at a block on a *separate* device (stand-in for the stick), glued by `dm-linear`, mounts RO
  and reads back correctly. No FUSE, no custom module.
- **`apfs_extents.py`** — a minimal read-only APFS reader (pure Python, no kernel/FUSE). On a real
  APFS image it parses GPT → NXSB → container omap → volume APSB → volume omap → fs-tree (a *virtual*
  b-tree: internal child pointers are resolved through the volume omap), finds a file's `FILE_EXTENT`
  records, reassembles the bytes straight from the raw device, and confirms a **byte-exact** SHA-256
  match. Verified on a single-extent file *and* a deliberately fragmented one (**12 extents**, multi-level
  b-tree).
- **`apfs_shadow_mkfs.c`** — builds the shadow file's inode with **libext2fs**, so a fragmented file gets
  a real ext4 **extent tree**, not the ≤4 inline extents a `debugfs` hack is limited to. It first marks
  the external (APFS) block range in-use, so extent-tree nodes are only ever allocated in the front
  metadata region (otherwise the kernel would read a tree node out of the APFS image → I/O error).
- **`assemble_shadow.sh`** — end to end: builds the shadow ext4 from `apfs_extents.py`'s plan, glues
  `[meta][raw-APFS-image]` with `dm-linear`, mounts RO, and the file reads back **byte-identical** to
  the macOS original (zero data copied, write refused). Passes for both the contiguous (1 extent) and
  fragmented (12 extent) fixtures.

## Test kit (one command)

```sh
# on a Mac: build the fixture (blank disk images, about a minute, 2.6 GB of output)
bash prototypes/apfs-shadow-ext4/make_macos_fixture.sh /path/to/fixture
# on Linux as root (ext4, loop, dm-linear; python3, cc, libext2fs headers, e2fsprogs, dmsetup):
sudo bash prototypes/apfs-shadow-ext4/run_test_kit.sh /path/to/fixture
# or in the build container:
sh tools/buildhost/run.sh 'bash prototypes/apfs-shadow-ext4/run_test_kit.sh /path/to/fixture'
```

`run_test_kit.sh` checks the image digests against `expected.json`, runs `test_reader.py`, serves every
expected file through shadow ext4 + dm-linear (byte-exact, six refused write attempts, backing images
unchanged), checks that no mapper or loop device is left, and ends with `TEST KIT: PASS` or `FAIL`.
It prints the kernel it ran on. Outside a container it installs nothing and stops if a tool is missing.

## Reproduce (the first, hand-made fixtures)

```sh
# 1. Make a real APFS fixture on macOS (a 200 KB file with known content):
FX=prototypes/apfs-shadow-ext4/.fixture; mkdir -p "$FX"
python3 -c 'open("'"$FX"'/track.src","wb").write(bytes((i*131+j*7)&0xff for i in range(50) for j in range(4096)))'
hdiutil create -size 128m -fs APFS -volname SHADOWTEST "$FX/src.dmg"
D=$(hdiutil attach "$FX/src.dmg" | awk 'NR==1{print $1}')
cp "$FX/track.src" /Volumes/SHADOWTEST/track.bin; sync; hdiutil detach "$D"
cp "$FX/src.dmg" "$FX/raw.img"   # the .dmg is already a flat GPT+APFS raw image

# 2. Parse APFS and emit the extent plan (byte-exact check):
python3 -I prototypes/apfs-shadow-ext4/apfs_extents.py "$FX/raw.img" "$FX/track.src" "$FX/plan.json"

# 3. Build the shadow ext4 + dm-linear and verify RO read in the build container:
sh tools/buildhost/run.sh 'bash prototypes/apfs-shadow-ext4/assemble_shadow.sh'
```

To exercise fragmentation, fill the volume completely with `dd` fillers, delete every other one, then
write the target (see the git history of this dir for the exact fixture commands); `apfs_extents.py`
reports the extent count, and `assemble_shadow.sh <raw> <src> <plan>` serves it through the extent tree.

## Checks added after review (PR #379)

- **Partition picker.** `apfs_extents.py` takes the one partition with the APFS type GUID that lies
  inside the image and starts with `NXSB`; an EFI partition in front is skipped, and a bare APFS
  partition image works too. The plan carries `part_byte_offset` (partition-relative) and
  `abs_byte_offset` (whole disk) separately, and every extent is bounded by the partition.
  `make_efi_fixture.py <gpt+apfs image> <out>` builds the two-entry GPT regression fixture; the previous
  reader fails on it (`no NXSB`).
- **Read-only is tested, not assumed.** A write that succeeds on the file, the mount, a read-write
  remount, the mapper or either loop device fails the smoke test, and the SHA-256 of both backing
  images must be unchanged after unmount.
- **ext4 layout.** See "Layout rules" in `DESIGN.md`: the device is padded to whole block groups and all
  group metadata is packed into the front region; `apfs_shadow_mkfs` refuses out-of-bounds mappings.

## Reader and fixture after the second review (PR #379)

- **Latest checkpoint.** Block 0 only locates the checkpoint descriptor area. The reader takes the
  container superblock with the highest transaction id and a valid Fletcher-64 checksum from that area,
  and refuses the volume if a newer one there fails its checksum.
- **Checksums and types.** Every object read (container omap, volume superblock, volume omap, every
  b-tree node) has its checksum and object type verified and must not be newer than the checkpoint.
  Any failure refuses the whole volume; nothing is mapped.
- **Skip and count.** A file with `UF_COMPRESSED` (decmpfs, inline or resource fork) or with a non-zero
  crypto id on an extent is skipped and counted. An encrypted volume is refused. Extents are looked up
  by the inode's data-stream id, so a resource fork is never mistaken for file content.
- **Fixture.** `make_macos_fixture.sh <out>` builds it on macOS with macOS tools from blank disk images:
  `diskutil partitionDisk` lays out the EFI partition and APFS itself, the audio is generated, one file
  is fragmented (21 extents here), two files are decmpfs-compressed, and a second image holds only an
  encrypted volume. It writes `expected.json` with the SHA-256 of every served file and of both images.
  The file hashes are the same on every rebuild; the image digests are not (UUIDs, timestamps).
  These are attached disk images, **not physical media**.
- **`test_reader.py <fixture dir>`** (pure Python): served files byte-exact against `expected.json`,
  fragmentation, skip counts, newest checkpoint used, a stale block 0 not trusted, and no mount for a
  corrupt newest superblock, block 0, container omap, fs-tree root, or an encrypted volume. Damage is
  patched in memory; the fixture is never written.

| File in the fixture | SHA-256 |
| --- | --- |
| `Music/track-01.wav` | `43bf9e835b58b599e5344b47805e37e883a20e3d1fbb7d9f757271ea282260c0` |
| `Music/track-02.wav` | `a5d04b72cde26dbe27d98a5ebcba4b71e2c8887c4f4bf2e1b558d653a9d1cae6` |
| `Music/fragmented.wav` | `366b3d722cc30a25b54ad2d240df21e85737eba8e17d43ad8a529fab0fb3f721` |

## Honest limits (why this is a prototype, not a driver)

- **Not the AZ04 kernel, not a real deck.** The container uses the Docker Desktop VM kernel. Basic ext4
  RO reads are identical across modern kernels, but final acceptance needs the `6.18.45-imb` kernel or a
  real PRIME 4 G2 / SYSTEM ONE, which neither the contributor nor the maintainer has on hand. **This is
  why it is a prototype / RFC, not a ready change** — nothing here touches the firmware, the edisksd hook
  or the release build.
- **Uncompressed, unencrypted by reference.** `decmpfs`-compressed files cannot be served by reference;
  the hybrid mode (`assemble_shadow.sh <raw> <src> <plan> <materialize>`) shows the ext4 side of the
  answer: such a file is copied into the metadata region and served from the same mount. The reader
  detects and skips `decmpfs` inodes but does not decompress them (libapfs does). FileVault
  volumes stay unsupported.
- **Python reader is still a prototype.** It verifies checksums and picks the latest checkpoint, but it
  does not validate the checkpoint map, does not handle a non-contiguous checkpoint area, snapshots or
  several volumes (all refused or ignored), and the end-to-end script still maps one file, not the
  directory tree. `apfs_shadow_mkfs.c` (libext2fs) is closer to production shape.

`DESIGN.md` also lists the alternatives audited against the AZ04 kernel config, and
`../apfs-fanotify-lazy/` is a working prototype of the fallback (fanotify pre-content lazy fill).

See `DESIGN.md` for what a real driver needs: `libapfs` from `apfs-fuse` (already pinned in
`tools/apfs-fuse/`) as the reader, the on-deck runtime (loop + dm-linear setup/teardown, RO mount,
library view, safe eject), edisksd-hook integration, bundle packaging, and gate coverage.
