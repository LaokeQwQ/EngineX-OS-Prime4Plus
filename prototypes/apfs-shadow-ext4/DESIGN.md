# Shadow-ext4 APFS read-only for AZ04 — design / integration RFC

Status: **RFC, superseded for the driver itself by `docs/apfs-shadow.md`** (`cmd/apfs-shadow`, a lab opt-in).
This document and the scripts next to it stay as the record of the technique and its review.

Original status: **RFC**. The technique is proven byte-exact in the build container (see `README.md`), but
nothing here is wired into the firmware yet, and it cannot be hardware-validated without a PRIME 4 G2 /
SYSTEM ONE. This doc is the plan for turning the prototype into a gated driver, for maintainer sign-off
**before** any edisksd-hook or release-build change lands.

## Why a new technique instead of the usual path

On the armhf Gen-2 decks APFS read-only ships as `apfs-fuse` (PR #370). AZ04 cannot use it, or
`lklfuse`, or a custom `fuse.ko`, or a rebuilt kernel — the full teardown is in the `apfs-readonly-fuse`
memory note and `README.md`. In one line: **no FUSE in the kernel, LoadPin+verity blocks out-of-tree
modules, and a signed boot chain (OTP fuses → RSA2048 SPL/U-Boot → verified `kernel.fit`) blocks a
rebuilt kernel.** The only userspace→kernel surface the AZ04 kernel accepts is a real block device with
a real filesystem, plus `loop` and device-mapper. Shadow-ext4 uses exactly those.

## Runtime model

Per inserted APFS stick, the edisksd hook would:

1. **Probe.** edisksd already reports `ID_FS_TYPE=apfs` (libblkid). On AZ04 only, instead of the RO HFS
   view path, enter the shadow flow. Refuse encrypted volumes (no mount, like a corrupt HFS+ volume
   falls back to RO). `decmpfs`-compressed files take the hybrid path of step 3.
2. **Scan.** Run the on-deck reader (libapfs) over the stick's APFS partition to enumerate every
   regular file's name, size, mode, mtime and physical extents. Budget it (nice, memory cap) like the
   `apfs-fuse`/`lklfuse` paths already are.
3. **Build the metadata image** on `/data` (small — directories + inodes only; a few MB for a big
   library). ext4, block size 4096 (matches APFS), extent-mapped, `^has_journal`. The image's logical
   size is `META + partition_size`; only the front `META` is ever populated. Reserve the external block
   range so extent-tree nodes stay in the front (see `apfs_shadow_mkfs.c`). This is the only novel
   artifact; everything downstream is stock kernel.
   **Hybrid:** a file that cannot be referenced (`decmpfs`-compressed, or inline in the inode) is
   decompressed by the reader and written into the metadata region as an ordinary ext4 file, under a
   size cap. Music is almost never APFS-compressed, so this is a few small files. Proven in
   `assemble_shadow.sh <raw> <src> <plan> <materialize>`: the copied file's blocks all stay below
   `META`, and it reads back byte-identical next to the referenced file.
4. **Assemble** `dm-linear`: `[meta.img on /data][the stick's APFS partition]`. Two `loop` devices (the
   meta image, and the stick — or map the partition directly), one `dmsetup` table. The inode extents
   were offset by `META` so they land on the real file data.
5. **Mount** the dm device read-only, then give it the same writable `Engine Library` overlay view on
   `/data` the HFS+/APFS paths already use (`HFS_READONLY` handling in the hook).
6. **Eject / pull.** Unmount the view, unmount the dm device, `dmsetup remove`, detach the loops, delete
   the meta image. On a pulled stick, lazy-detach like the other paths. Nothing is ever written to the
   stick (it is mounted through a read-only loop; the ext4 is RO; the APFS bytes are never opened RW).

Rescan cost on insert is the main UX question (seconds on a big library). Options: cache the meta image
keyed by the APFS checkpoint xid + volume uuid, rebuild only when the stick changed.

## Components to build

| Piece | From the prototype | Production form |
| --- | --- | --- |
| APFS reader | `apfs_extents.py` | `libapfs` (sgan81/apfs-fuse, pinned in `tools/apfs-fuse/`) in a small C++ tool; walks the checkpoint ring, verifies Fletcher, detects `decmpfs`/crypto |
| ext4 builder | `apfs_shadow_mkfs.c` | same approach, static `libext2fs`; emits the directory tree + extent-tree inodes for the whole volume |
| Runtime | `assemble_shadow.sh` | C in the edisksd hook: loop + dm-linear + mount + view + teardown, mirroring the HFS+/`lklfuse` policy state machine |
| Packaging | — | `build-data-bundle.py`: ship `bin/apfs-shadow` in the **AZ04** bundle (the inverse of the current `--apfs-fuse`, which refuses AZ04); static aarch64, machine-checked like `fsck.hfsplus` |
| Build | — | `tools/apfs-shadow/build.sh` building libapfs + static libext2fs for aarch64, cached like `~/.cache/enginex-apfs-fuse/`; `e2fslibs-dev` + static e2fsprogs in the build host |
| Gate | — | static audit: `bin/apfs-shadow` is a static ARM64 ELF; AZ04 bootstrap sandbox builds a shadow mount over a captured APFS fixture and checks a byte-exact read |

## Tests (fail-before/pass-after)

- `apfs_shadow_mkfs` unit: contiguous, fragmented (>4 extents → extent tree), multi-file, max inline,
  and the raw-region-reservation invariant (no tree node ≥ `meta_blocks`).
- reader unit: single/multi-level b-tree, fragmented file, decmpfs → refused, crypto → refused.
- hook policy (mirror `test_edisksd_hook.c`): apfs probe → shadow build → mount → view; scan failure →
  no mount; decmpfs/crypto → no mount; eject busy → refused; pulled → lazy; build failure → no mount.
- `test_data_bundle`: `bin/apfs-shadow` packaged for PRIME 4 G2 / SYSTEM ONE, never for armhf; static;
  arch-checked. Fails on `main`.
- AZ04 bootstrap sandbox: end-to-end byte-exact read over a captured APFS image.
- `REGRESSION-CHECKLIST.md`: a new row, `[NO AUTOMATED TEST]` for the real-deck part.

## Alternatives audited

Checked against the full kernel config of the official SYSTEM ONE 5.3.0 image (`IKCONFIG`). Paths that
would defeat the signed boot chain or LoadPin are out of scope.

| Path | AZ04 kernel | Verdict |
| --- | --- | --- |
| FUSE, CUSE | not set | closed |
| ublk, NBD, TCMU, VDUSE, dm-user (a block device served from userspace) | not set / absent | closed |
| userfaultfd | not set | closed |
| NFS, CIFS, 9p, Ceph (a local server as the file system) | absent | closed |
| EROFS with external blob devices | not set | closed |
| a vendor driver that knows APFS | none: only `hfs`, `hfsplus`, `exfat`, `ntfs3`, `overlay` modules | closed |
| squashfs (`=y`), exfat, vfat as the shadow file system | present | cannot reference foreign blocks as freely as ext4 extents |
| **shadow ext4 + dm-linear** (this RFC) | ext4, loop, dm-linear present | **zero copy, kernel I/O**; hybrid copy for compressed files |
| **fanotify pre-content lazy fill** (plan B, below) | `FANOTIFY_ACCESS_PERMISSIONS=y` | works for any file; copies what is read to `/data` |
| `LD_PRELOAD` interposition in Engine (it is dynamically linked, the AZ04 hook exists) | n/a | large surface (Qt, SQLite, `mmap`, `statfs`), audio-thread risk, edisksd sees no drive |
| local streaming gateway serving the tracks | n/a | not a drive: the stick's Engine Library, playlists and cues are lost |
| plain import copy to `/data` or SD | n/a | simple, slow, needs the space up front |
| Engine Remote Library emulation | n/a | closed protocol, unknown effort |

## Plan B: fanotify pre-content lazy fill

Prototype in `../apfs-fanotify-lazy/`. A sparse stub file per APFS file lives on an ext4 on `/data`; a
daemon holds a `FAN_CLASS_PRE_CONTENT` group with `FAN_PRE_ACCESS` on it; the kernel stops each reader
before it reads a range, the daemon copies that range from the APFS extents (or decompresses it) into
the stub and allows the read. Proven byte-exact on the fragmented 12-extent fixture: a 4 KiB read fills
64 KiB, a full read fills the file once, a second read copies nothing, other files are untouched.

Compared with shadow ext4: it handles compressed files and needs no dm device, but every byte read is
written to `/data` once (eMMC wear, cache space and eviction), and three things need care in a driver:

- the events are Linux 6.14+; the prototype ran on Debian's 7.3.4 kernel in QEMU, **not** on
  `6.18.45-imb`, whose config has the option but which nobody here can boot;
- if the daemon dies, unfilled ranges read as zeros, so the stubs must only be reachable through a
  mount that goes away with the daemon;
- a read event fires for every read even after the file is full (4099 events for three reads in the
  test), so a driver marks inodes one by one and drops the mark when a file is complete.

Recommendation: shadow ext4 with the hybrid copy stays the primary design; plan B is the fallback if
dm-linear over a hot-plugged USB partition turns out to misbehave on the deck.

## Maintainer decisions for v1 (PR #379, 2026-12-05)

Shadow ext4 is accepted as an **opt-in AZ04 lab prototype, not for release yet**.

1. **Scope.** One unencrypted, uncompressed 4 KiB APFS volume on disposable media. Pin the latest valid
   checkpoint, bound the extent math, enforce read-only on the backing devices, the mapper and the
   journal-free ext4 mount. The read-only library-view policy does not know shadow ext4: track the
   owned mapper and its original partition identity explicitly, keep a busy mount intact on eject, and
   prevent any reuse after removal or replacement. No fanotify in v1 (a missing helper must not turn a
   sparse stub into silent zeros).
2. **Rescan per insert**, no cache. Measure time to a browsable library and to a playable file on small
   and fragmented sticks, also with playback and a second stick active. Initial targets (not measured):
   p95 within 3 s for a typical fixture, 8 s scan/build cutoff. Keep the space reserve; do not hold the
   shared mount lock during scan/build. A cache only if cold scans justify it.
3. **`decmpfs`: skip and count** in v1. The hybrid copy stays a separate opt-in experiment (start at
   32 MiB decoded per file, 64 MiB per volume, global scratch quota); never fall back to copying the stick.
4. **Fixture.** A reproducible macOS-created image from blank disposable media: generated audio, an EFI
   partition before APFS, a fragmented file, expected SHA-256 hashes; pinned in `ENGINEX_LAB`, tested
   against copies. Report the build-host sandbox and JP24/RMZ2 hardware acceptance separately.

## Layout rules found with the EFI + APFS fixture

A stick whose size is not exactly one 128 MiB block group exposed two rules the first prototype broke;
`assemble_shadow.sh` and `apfs_shadow_mkfs` now enforce both.

- **The file system must cover the whole partition.** `mke2fs` drops a short last block group and the
  kernel rejects an extent past the end of the file system. The device is padded to whole block groups;
  the pad maps to the sparse tail of the metadata image and no extent may point into it.
- **No group metadata inside the APFS region.** The kernel refuses an extent that overlaps a block
  group's bitmaps or inode table. `flex_bg` + `packed_meta_blocks=1` pack them at the start, and
  `sparse_super2` with `num_backup_sb=0` removes the superblock copies. The front region therefore grows
  with the stick: two bitmap blocks per 128 MiB group, about 64 MiB per TiB, plus the inode tables.
