# Lazy fill through fanotify pre-content events — plan B for read-only APFS on AZ04

Fallback to `../apfs-shadow-ext4/` (see its `DESIGN.md` for the comparison and the open questions).
Nothing here touches the firmware.

A sparse stub file on ext4 stands in for an APFS file. `fan_lazy.c` holds a `FAN_CLASS_PRE_CONTENT`
fanotify group with `FAN_PRE_ACCESS` on the file system. The kernel stops a reader before it reads a
range; the daemon copies that range from the file's APFS extents on the raw device into the stub, then
allows the read. A failed copy denies the read, so a reader gets an error and never zeros.

The AZ04 kernel has what this needs (`CONFIG_FANOTIFY_ACCESS_PERMISSIONS=y`, 6.18 >= 6.14, ext4).
The Docker Desktop kernel does not, so `run-vm.sh` boots Debian's trixie-backports arm64 kernel in QEMU
(TCG, a few seconds) with an initramfs holding the fixture.

## Result (kernel 7.3.4+deb13-arm64, fragmented 12-extent APFS fixture, 8 MiB file)

| Step | Result |
| --- | --- |
| read one 4 KiB block from the middle | correct bytes; 1 event, 64 KiB filled of 8192 |
| read the whole file | byte-identical to the macOS original; 8388608 bytes filled |
| read it again | byte-identical; nothing copied twice |
| another file on the same file system | untouched |

## Reproduce

Make the fragmented fixture and its plan as `../apfs-shadow-ext4/README.md` describes, then:

```sh
sh tools/buildhost/run.sh 'bash prototypes/apfs-fanotify-lazy/run-vm.sh <raw.img> <track.src> <plan.json>'
```

## Limits

- Not the AZ04 kernel and not a deck: the VM proves the mechanism on a mainline-derived kernel only.
- One stub file, a fixed extent map, no directory tree, no eviction of filled data.
- Read data is written to the stub once: on a deck that is `/data` (space and eMMC wear).
- If the daemon dies, unfilled ranges read as zeros; a driver must take the mount down with it.
- An event fires on every read, filled or not; a driver marks inodes and unmarks complete files.
