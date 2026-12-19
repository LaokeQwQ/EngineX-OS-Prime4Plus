#!/usr/bin/env python3
# Regression fixture for the partition picker: rebuild a GPT+APFS image as a two-entry GPT disk with
# an EFI system partition IN FRONT of the APFS one (what macOS writes on real sticks). The APFS
# partition bytes are copied unchanged; APFS addresses are partition-relative, so the volume stays valid.
#   make_efi_fixture.py <gpt+apfs image> <out image>
import struct, sys, uuid, zlib
sys.path.insert(0, __file__.rsplit("/", 1)[0])
import apfs_extents as ax

SECTOR, EFI_SECTORS, ENTRIES, ESIZE = 512, 2048, 128, 128
EFI_GUID = uuid.UUID("C12A7328-F81F-11D2-BA4B-00A0C93EC93B").bytes_le

def main():
    src, out = sys.argv[1], sys.argv[2]
    img = ax.Img(src)
    off, length = ax.find_apfs_partition(img)
    apfs = img.read_at(off, length)
    efi_first = 2048; apfs_first = efi_first + EFI_SECTORS; apfs_last = apfs_first + length // SECTOR - 1
    total = apfs_last + 1 + 33                      # room for the backup table and header
    def entry(tguid, first, last, name):
        return tguid + uuid.uuid4().bytes_le + struct.pack("<QQQ", first, last, 0) + name.encode("utf-16le").ljust(72, b"\0")
    table = (entry(EFI_GUID, efi_first, apfs_first - 1, "EFI System Partition") +
             entry(ax.APFS_PART_GUID, apfs_first, apfs_last, "APFS")).ljust(ENTRIES * ESIZE, b"\0")
    disk = uuid.uuid4().bytes_le
    def header(me, other, table_lba):
        h = struct.pack("<8sIIIIQQQQ16sQIII", b"EFI PART", 0x10000, 92, 0, 0, me, other, 34, total - 34, disk,
                        table_lba, ENTRIES, ESIZE, zlib.crc32(table))
        return (h[:16] + struct.pack("<I", zlib.crc32(h)) + h[20:]).ljust(SECTOR, b"\0")
    with open(out, "wb") as f:
        f.truncate(total * SECTOR)
        f.seek(SECTOR); f.write(header(1, total - 1, 2)); f.write(table)
        f.seek(apfs_first * SECTOR); f.write(apfs)
        f.seek((total - 33) * SECTOR); f.write(table); f.write(header(total - 1, 1, total - 33))
    print(f"{out}: EFI at LBA {efi_first}, APFS at LBA {apfs_first} ({length} bytes)")

if __name__ == "__main__":
    main()
