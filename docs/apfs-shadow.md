# Read-only APFS on AZ04 through shadow ext4 (experimental, opt-in)

Status: **opt-in, off by default for PRIME 4 G2 / SYSTEM ONE (not yet run on physical AZ04 hardware).**
Enable via **"APFS drives (read-only, experimental)"** in deck `Profile -> Library` or the Web Console.
It follows the RFC in `prototypes/apfs-shadow-ext4/` (PR #379) and PR #444.

## Why

The AZ04 5.4.0 stock kernel (`6.18.54-imb-2026-09-25-rt6`) has `# CONFIG_FUSE_FS is not set`, no `fuse.ko`,
and loads no module from outside the root file system, so `apfs-fuse` (the Gen-1 / 32-bit Gen-2 path)
cannot run there. It does have `CONFIG_EXT4_FS=y`, `CONFIG_BLK_DEV_LOOP=y`, and `CONFIG_BLK_DEV_DM=y`
built in. `apfs-shadow` uses only those.

## How it works

For one inserted APFS stick, `apfs-shadow mount <partition> <mountpoint>`:

1. **Scans** the volume in user space (`internal/apfsro`): the directory tree and the physical extents
   of every regular file. Nothing on the stick is opened for writing.
2. **Writes a metadata image** on `/data` (`internal/shadowext4`): a journal-free ext4 with the
   directories and one inode per file, whose extents point at the APFS blocks. No file data is copied.
   The image has no name (`O_TMPFILE`), so nothing can be left behind in `/data/enginex/apfs-shadow`.
3. **Glues** `[metadata image][APFS container]` with a read-only dm-linear table and **mounts** it
   `ro,nosuid,nodev,noatime,noload`. The device-mapper and loop ioctls are issued directly: the deck has no
   `dmsetup`.
4. Asks the kernel for a **deferred remove** of the mapper and then waits. When the file system is
   unmounted, the kernel drops the mapper, the loop device and the image by itself. That also holds
   after a lazy detach and when the driver is killed.

The edisksd hook starts it exactly like `apfs-fuse`: on a private stage, moved onto edisksd's target,
recorded with the driver's pid, with the same writable `Engine Library` view on `/data`. The hook picks
`apfs-fuse` where it exists and `apfs-shadow` only where it does not.

## What is served and what is refused

| Case | Result |
| --- | --- |
| One unencrypted volume, 4 KiB blocks, behind a GPT with or without an EFI partition | served |
| Directories, Unicode names (bytes kept as stored, NFC or NFD), timestamps with nanoseconds | served |
| Fragmented files, sparse files, hard links, clones | served |
| `decmpfs`-compressed files, encrypted files, symlinks, special files, names ext4 cannot hold | skipped and counted |
| Encrypted volume, more than one volume, snapshots or a pending revert, Fusion, sealed volume | volume refused |
| Any object with a bad checksum, wrong type or id, or newer than the checkpoint | volume refused |
| The newest container superblock fails its checksum, or its checkpoint map is inconsistent | volume refused |
| A file extent outside the container, overlapping or not block-aligned | volume refused |
| More than 250 000 files and directories, or 2 000 000 extents | volume refused |

A refused volume falls back to the stock mount, which fails as it does today (`Incompatible Format`).

The checkpoint is the container superblock with the highest transaction id in the checkpoint
descriptor area, never the copy in block 0. Names are not case-folded: ext4 here is case-sensitive,
while a default APFS volume is not, so a library path stored with different case than the file's name
would not resolve.

## Read-only, at every layer

- the stick is opened read-only and reached only through a read-only mapper;
- the loop device over the metadata image is read-only;
- the image carries the ext4 `read-only` and `shared_blocks` features, so the kernel refuses a
  read-write mount whatever the mount options say; there is no journal to replay.

`tools/apfs-shadow/test_mount.sh` tries a write at each layer and compares the image digests after.

## Opting in

Off by default; nothing changes until opted in:

- Enable **"APFS drives (read-only, experimental)"** in deck `Profile -> Library` or the Web Console
  (writes `apfs_shadow=1` to `/data/enginex/ui/settings.conf`, shown on PRIME 4 G2 / SYSTEM ONE only).
- Legacy lab marker fallback: `touch /data/enginex/apfs-shadow.enable` still works when `apfs_shadow`
  is absent from `settings.conf` (an explicit `apfs_shadow=0` turns it off).
- `build-release.sh` ships static arm64 `bin/apfs-shadow` inside PRIME 4 G2 / SYSTEM ONE bundles only
  (never on Gen-1 or 32-bit Gen-2 armhf bundles).

`/data/enginex/apfs-shadow/last-mount.json` records the last mount: files, directories, what was
skipped, and `scan_ms`, `build_ms`, `mount_ms`; or the reason a volume was refused.

## Tests

| Test | Needs | Covers |
| --- | --- | --- |
| `go test ./internal/apfsro/` | nothing | synthetic containers: tree, hard link, sparse, skip counts, 29 refusals, bad extents, limits; `FuzzOpen` |
| `go test ./internal/shadowext4/ ./internal/shadowmount/` | e2fsprogs | `e2fsck -fn` clean, every file read back with `debugfs`, metadata in the front region, 60 000-file scale |
| `go test ./internal/apfsro/` with `APFS_SHADOW_FIXTURE` | the macOS fixture | 333 entries byte-exact, mtime, links, clone, sparse file, refused images |
| `tools/apfs-shadow/test_mount.sh <fixture>` | root, a real kernel | the whole tree through the kernel, read-only at every layer, Eject, refused Eject, lazy detach, killed driver, pulled stick, re-plug, stale mapper, refusals, budget, reserve, two sticks |
| `test_edisksd_hook.c` (`test_apfs_unit`, `--mounts`) | root for `--mounts` | opt-in and driver choice; the APFS flow with the shadow driver (mock); with `APFS_SHADOW_BIN` and `APFS_SHADOW_FIXTURE`, the real driver under the hook |
| `test_data_bundle.py` | nothing | packaged for AZ04 only, static arm64, needs the edisksd hook, lab builds only |

The fixture is built on a Mac with `bash tools/apfs-shadow/make_macos_fixture.sh <dir>` (about a
minute, 3.6 GB). File hashes are reproducible; image digests are not. In the firmware lab it lives in
`<ENGINEX_LAB>/apfs-shadow-fixture`.

## Cost

Measured in the build container (Apple M4 Max, image files, Docker VM kernel), not on a deck:

| Volume | Scan | Build | Metadata image written |
| --- | --- | --- | --- |
| fixture: 318 files, 2 GiB container | 2 ms | 1 ms | under 1 MiB |
| synthetic: 60 000 files in 4 800 folders, 469 GiB container | 83 ms | 126 ms | 64 MiB |

The scan on a deck is bounded by the stick's random-read speed, which these numbers do not show. The
metadata image grows with the stick: two bitmap blocks per 128 MiB block group (about 64 MiB per TiB)
plus 256 bytes per file. A mount fails if scan and build exceed 8 s, or if `/data` would be left with
less than 512 MiB free.

## Not done

- **No AZ04 hardware run.** Everything above ran on kernels `7.0.14-linuxkit` (Docker VM); the earlier
  prototype also ran on `7.2.9+deb13-arm64`. `6.18.45-imb` is untested, including dm-linear over a
  hot-plugged USB partition.
- No timing on a deck: time to a browsable library and to a playable file, with playback and a second
  stick active (the v1 targets are p95 within 3 s and an 8 s cutoff).
- Compressed files are skipped, not decoded.
- Large directories are linear (no hashed index): a lookup in a folder of 10 000 files reads the whole
  folder once, then the kernel caches it.
- The fixture is built on attached disk images, not on a physical stick; macOS would not snapshot it,
  so the snapshot refusal is tested on synthetic containers only.
