# Local build-host container

A Docker stand-in for the build host in [`release-workflow.md`](../../.claude/rules/release-workflow.md)
(section 2), for contributors who do not have it. Debian trixie arm64 like the build host: its armhf
GCC 14.2 rebuilds the committed `libengine-ui-hook.so` and `libedisksd-hook.so` byte for byte (the
check in `tests/test_rootfs_overlay.sh`), `gcc-13-arm-linux-gnueabihf` builds `hfsplusx.ko`, Go 1.27.1
is in `/etc/profile.d/buildtools.sh`, plus `debugfs`, `systemd-analyze`, `qemu-user` without binfmt,
cmake/meson for `apfs-fuse` and `lklfuse`, and Node, NumPy and SciPy for the Python suites.

```sh
sh tools/buildhost/run.sh 'go test -race ./...'
sh tools/buildhost/run.sh 'bash tests/test_rootfs_overlay.sh'
sh tools/buildhost/run.sh 'cd tools/edisksd-hook && gcc -O1 -g -Wall -Wextra -Werror -o /tmp/t test_edisksd_hook.c -ldl -lpthread && cd /tmp && ./t && unshare -m ./t --mounts'
```

The checkout is mounted at `/src`. The named volume `enginex-buildhost-work` at `/work` holds
firmware, build outputs and caches (`HFSPLUSX_CACHE`, Go caches): never write them into the
worktree; `TMPDIR` points there too, because `build-release.sh` keeps three 500 MB root file systems
in its work directory and a memory-backed `/tmp` runs a default 8 GB Docker VM out of memory. `/tmp`
itself is a small tmpfs (see below). The container is privileged because the hook `--mounts`
tests, the release gate (`unshare` + `chroot`) and FUSE mount things.

## Firmware lab

Many tests and sandboxes read `<firmware-lab>` (`ENGINEX_LAB`): official images, Engine's QML
resources, unpacked root file systems. `fetch-lab.sh` builds one in `/work/lab` from the official
Engine OS downloads (about 14 GB with legacy 5.3.0/5.0.4 fixtures, ~15 minutes the first time):

```sh
sh tools/buildhost/run.sh 'bash tools/buildhost/fetch-lab.sh'
```

Every image is checked against `firmware.sha256` before anything is taken from it; the Gen-1 5.4.0
values match `cmd/enginex-installer/restore_stock.go`, and the Gen-2 5.4.0 values are measured from
the same official CDN release (`5.3.0` and `5.0.4` fixtures are kept for legacy sandboxes). It
extracts `5.4.0/qrc`, `5.3.0/qrc`, and `5.0.4/qrc` (`extract_qrc.py`, as `build-release.sh` does),
`5.4.0/tree`, `5.3.0/tree`, and `5.0.4/tree`, the 5.4.0 SC LIVE 4 and SYSTEM ONE root file systems
used by the gate and bootstrap sandbox, and a static `sbin/fsck.hfsplus`. `run.sh` sets `ENGINEX_LAB`
and links the legacy default path to it. With the lab, `python3 -m unittest discover -s tools/az01-packer`
runs all of its tests, and the bootstrap sandbox runs for SC LIVE 4, JC11S (the PRIME4PLUS image is
the SC LIVE 4 one: `JC11S_ROOTFS=$ENGINEX_LAB/<SC LIVE 4 rootfs>`) and AZ04. It has none of the
maintainer's own captures (real-deck logs, the rekordbox test archive), so the tests that need those
still skip.

A release build: `build-release.sh <version> $ENGINEX_LAB/fw-5.4.0 none $ENGINEX_LAB/sbin/fsck.hfsplus <out>`;
the gate's previous build comes from the GitHub Release.

## What it is not

On an ARM machine with 32-bit EL0 the decks' armhf code runs natively. On Apple Silicon (no
AArch32) it runs through the container runtime's `qemu-arm` binfmt handler, so:

- **Directory offsets**: the host kernel takes an emulated 32-bit program for a 64-bit one and
  hands it 64-bit ext4/overlayfs hash offsets; 32-bit `readdir` then stops early with `EOVERFLOW`.
  `/tmp` is a tmpfs, whose offsets are small, so tests that create their tree there are fine.
- **Mount ids**: qemu-user does not carry `statx`'s `stx_mnt_id`, so `mount_id()` is always 0 and
  the armhf `test_edisksd_hook --mounts` run cannot pass. Run `--mounts` natively (arm64) and under
  ASan here; the armhf `--mounts` run still needs a host with 32-bit EL0.
- **Static test binaries** that rely on `dlsym(RTLD_NEXT)` (the hook tests) must be linked
  dynamically; the armhf glibc is installed for that.
- **fscrypt**: qemu-user does not pass the fscrypt ioctls (`FS_IOC_ADD_ENCRYPTION_KEY`), so the
  stock `encrypt-fs.sh` in the JC11S first-boot step of `test_sclive4_bootstrap.sh` reports "kernel too
  old" and asks for a reboot (exit 99), on `main` as well. The SC LIVE 4 and AZ04 runs pass.
- Engine starts slower under emulation than natively, as on the old x86 host.

A release still goes through the build host, the private signing key and the real-deck checks.
