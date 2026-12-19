#!/usr/bin/env python3
# Reader tests over the macOS-made fixture (make_macos_fixture.sh). Pure Python, no kernel needed.
#   test_reader.py <fixture dir with apfs-fixture.img, apfs-encrypted.img, expected.json>
# Damaged and stale images are simulated by patching blocks in memory; the fixture files are not written.
import hashlib, json, sys
sys.path.insert(0, __file__.rsplit("/", 1)[0])
import apfs_extents as ax

class Patched(ax.Img):
    """The image with some 4 KiB blocks replaced (byte offset -> bytes)."""
    def __init__(self, path, patches): super().__init__(path); self.patches = patches
    def read_at(self, off, n):
        data = bytearray(super().read_at(off, n))
        for poff, pdata in self.patches.items():
            lo, hi = max(off, poff), min(off + n, poff + len(pdata))
            if lo < hi: data[lo - off:hi - off] = pdata[lo - poff:hi - poff]
        return bytes(data)

failed = 0
def check(name, ok, detail=""):
    global failed
    failed += not ok
    print(f"{'PASS' if ok else 'FAIL'}: {name}{' (' + detail + ')' if detail else ''}")

def refused(name, img, needle):
    try: ax.scan(img, log=lambda *_: None)
    except ax.Refuse as e: check(name, needle in str(e), str(e))
    else: check(name, False, "the volume was served")

def flip(img, byte_off):
    b = bytearray(img.read_at(byte_off, 4096)); b[100] ^= 0xff
    return {byte_off: bytes(b)}

def main():
    d = sys.argv[1]; main_img = f"{d}/apfs-fixture.img"
    want = json.load(open(f"{d}/expected.json"))
    img, info = ax.scan(main_img, log=lambda *_: None)
    got = {f["path"]: f for f in info["files"]}
    for path, sha in want["files"].items():
        f = got.get(path)
        check(f"served byte-exact: {path}", f is not None and hashlib.sha256(ax.file_bytes(img, f)).hexdigest() == sha,
              f"{len(f['extents'])} extent(s)" if f else "missing")
    for path, n in want["min_extents"].items():
        check(f"fragmented: {path}", len(got[path]["extents"]) >= n, f"{len(got[path]['extents'])} extents")
    check("skip counts", info["skipped"] == want["skipped"], json.dumps(info["skipped"]))
    check("no compressed file is served", not any(p.startswith("Notes/") for p in got))
    check("an EFI partition precedes APFS", info["part_off"] > 100 << 20, f"APFS at byte {info['part_off']}")

    base = info["part_off"]; bs = info["block_size"]; blk = lambda n: base + n * bs
    # every container superblock in the checkpoint descriptor area, oldest first
    b0 = img.read_at(base, bs); desc_base, desc_blocks = ax.u64(b0, 112), ax.u32(b0, 104)
    sbs = sorted((ax.u64(b, 16), desc_base + i, b) for i in range(desc_blocks)
                 for b in [img.read_at(blk(desc_base + i), bs)] if b[32:36] == b"NXSB" and ax.checksum_ok(b))
    check("the newest checkpoint is used", info["xid"] == sbs[-1][0], f"xid {info['xid']} of {[x for x, _, _ in sbs]}")

    # block 0 replaced by the oldest valid superblock: the reader must still use the newest checkpoint
    stale = Patched(main_img, {base: sbs[0][2]})
    _, info2 = ax.scan(stale, log=lambda *_: None)
    check("a stale block 0 is not trusted", sbs[0][0] < sbs[-1][0] and info2["xid"] == info["xid"]
          and [f["extents"] for f in info2["files"]] == [f["extents"] for f in info["files"]],
          f"block 0 xid {sbs[0][0]}, used xid {info2['xid']}")

    refused("newest superblock corrupt -> no mount", Patched(main_img, flip(img, blk(info["blocks"]["nxsb"]))), "fails its checksum")
    refused("block 0 corrupt -> no mount", Patched(main_img, flip(img, base)), "block 0")
    refused("container omap corrupt -> no mount", Patched(main_img, flip(img, blk(info["blocks"]["container_omap"]))), "bad checksum")
    refused("fs-tree root corrupt -> no mount", Patched(main_img, flip(img, blk(info["blocks"]["fs_root"]))), "bad checksum")
    refused("encrypted volume -> no mount", ax.Img(f"{d}/apfs-encrypted.img"), "is encrypted")
    print("ALL PASS" if not failed else f"{failed} FAILED"); sys.exit(1 if failed else 0)

if __name__ == "__main__":
    main()
