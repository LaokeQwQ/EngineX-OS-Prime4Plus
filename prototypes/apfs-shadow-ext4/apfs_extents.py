#!/usr/bin/env python3
# Read-only APFS reader for the shadow-ext4 prototype: from a raw disk image (GPT + APFS) or a bare
# APFS partition image, list every regular file with its physical extents, WITHOUT the kernel or FUSE.
#   apfs_extents.py --list <image> [<out.json>]          every file, skipped counts, checkpoint xid
#   apfs_extents.py <image> <expected file> <plan.json>  the file with the same size and bytes -> plan
# v1 scope (PR #379): one unencrypted volume, 4 KiB blocks. The reader
#   - takes the container superblock with the highest transaction id from the checkpoint descriptor
#     area, never the copy in block 0, and stops if a newer one there fails its checksum;
#   - verifies the Fletcher-64 checksum and the type of every object it reads;
#   - skips and counts decmpfs-compressed and encrypted files; refuses an encrypted volume.
# Still a prototype: no snapshots, no multi-volume containers, no non-contiguous checkpoint area.
import hashlib, itertools, json, struct, sys

SECTOR = 512
# GPT type GUID 7C3457EF-0000-11AA-AA11-00306543ECAC as stored on disk (first three fields little-endian)
APFS_PART_GUID = bytes.fromhex("ef57347c0000aa11aa1100306543ecac")
OBJ_PHYS = 32
BTNODE_ROOT, BTNODE_LEAF, BTNODE_FIXED = 0x1, 0x2, 0x4
BTREE_INFO_SZ = 40
# o_type (low 16 bits)
OT_NX_SUPERBLOCK, OT_BTREE, OT_BTREE_NODE, OT_OMAP, OT_FS = 0x1, 0x2, 0x3, 0xb, 0xd
# j_key types (high 4 bits of obj_id_and_type)
J_INODE, J_XATTR, J_FILE_EXTENT, J_DIR_REC = 3, 4, 8, 9
ROOT_DIR_INO = 2
UF_COMPRESSED = 0x20                    # bsd_flags: the content is in a decmpfs xattr / resource fork
INO_EXT_TYPE_DSTREAM = 8
APFS_FS_UNENCRYPTED = 0x1               # apfs_fs_flags
INCOMPAT_CASE_INSENSITIVE, INCOMPAT_NORMALIZATION_INSENSITIVE = 0x1, 0x8
S_IFMT, S_IFREG, S_IFDIR = 0o170000, 0o100000, 0o040000

class Refuse(SystemExit):
    """The volume is outside what the prototype serves, or it is damaged: nothing may be mapped."""
    def __init__(self, why): super().__init__(f"REFUSED: {why}")

def u16(b, o): return struct.unpack_from("<H", b, o)[0]
def u32(b, o): return struct.unpack_from("<I", b, o)[0]
def u64(b, o): return struct.unpack_from("<Q", b, o)[0]

def fletcher64(block):
    """APFS object checksum over the block without its first 8 bytes."""
    words = struct.unpack_from(f"<{(len(block) - 8) // 4}I", block, 8)
    s1 = sum(words) % 0xffffffff
    s2 = sum(itertools.accumulate(words)) % 0xffffffff
    c1 = 0xffffffff - ((s1 + s2) % 0xffffffff)
    c2 = 0xffffffff - ((s1 + c1) % 0xffffffff)
    return (c2 << 32) | c1

def checksum_ok(block): return u64(block, 0) == fletcher64(block)

class Img:
    def __init__(self, path):
        self.f = open(path, "rb"); self.size = self.f.seek(0, 2)
    def read_at(self, off, n): self.f.seek(off); return self.f.read(n)

def find_apfs_partition(img):
    """Return (whole-disk byte offset, byte length) of the one APFS partition.
    A partition counts only if its GPT type GUID is APFS, it lies inside the image and it starts with
    a container superblock; an EFI or other partition in front of it is skipped. No GPT but NXSB at
    byte 0 means the image is an already identified APFS partition (offset 0)."""
    if img.read_at(OBJ_PHYS, 4) == b"NXSB": return 0, img.size
    hdr = img.read_at(1 * SECTOR, SECTOR)
    if hdr[:8] != b"EFI PART": raise Refuse("neither a GPT disk nor an APFS partition")
    part_lba = u64(hdr, 72); nparts = u32(hdr, 80); psize = u32(hdr, 84)
    if not (128 <= psize <= 4096 and nparts <= 1024): raise Refuse("implausible GPT entry table")
    table = img.read_at(part_lba * SECTOR, nparts * psize)
    found = []
    for i in range(nparts):
        e = table[i*psize:(i+1)*psize]
        if len(e) < 48 or e[:16] != APFS_PART_GUID: continue
        first, last = u64(e, 32), u64(e, 40)
        if not (first <= last and (last + 1) * SECTOR <= img.size):
            raise Refuse(f"GPT entry {i}: APFS partition outside the image")
        if img.read_at(first * SECTOR + OBJ_PHYS, 4) != b"NXSB":
            raise Refuse(f"GPT entry {i}: APFS type GUID but no container superblock")
        found.append((first * SECTOR, (last - first + 1) * SECTOR))
    if len(found) != 1: raise Refuse(f"expected exactly one APFS partition, found {len(found)}")
    return found[0]

class Apfs:
    def __init__(self, img, part_off, part_len):
        self.img = img; self.base = part_off; self.part_len = part_len; self.bs = 4096
        # Block 0 only locates the checkpoint descriptor area. Its copy of the superblock can be older
        # than the current one, so nothing else is taken from it.
        b0 = img.read_at(part_off, 4096)
        if b0[OBJ_PHYS:OBJ_PHYS+4] != b"NXSB" or not checksum_ok(b0): raise Refuse("block 0 is not a valid container superblock")
        if u32(b0, 36) != 4096: raise Refuse(f"block size {u32(b0, 36)} (only 4096 is served)")
        desc_blocks, desc_base = u32(b0, 104), u64(b0, 112)
        if desc_blocks & 0x80000000 or desc_base >> 63: raise Refuse("non-contiguous checkpoint descriptor area")
        if not 0 < desc_blocks <= 4096: raise Refuse("implausible checkpoint descriptor area")
        best = None; bad_xid = -1
        for i in range(desc_blocks):
            blk = self.raw_block(desc_base + i)
            if blk[OBJ_PHYS:OBJ_PHYS+4] != b"NXSB" or u32(blk, 24) & 0xffff != OT_NX_SUPERBLOCK: continue
            xid = u64(blk, 16)
            if not checksum_ok(blk): bad_xid = max(bad_xid, xid); continue
            if best is None or xid > best[0]: best = (xid, desc_base + i, blk)
        if best is None: raise Refuse("no valid container superblock in the checkpoint descriptor area")
        if bad_xid > best[0]:
            raise Refuse(f"the newest container superblock (xid {bad_xid}) fails its checksum")
        self.xid, self.nxsb_paddr, nxsb = best
        self.block0_xid = u64(b0, 16)
        if u32(nxsb, 36) != 4096: raise Refuse("block size changed between checkpoints")
        if u64(nxsb, 40) * self.bs > part_len: raise Refuse("the container is larger than its partition")
        self.nx_omap_oid = u64(nxsb, 160)
        max_fs = min(u32(nxsb, 180), 100)
        self.fs_oids = [o for o in (u64(nxsb, 184 + 8*i) for i in range(max_fs)) if o]

    def raw_block(self, paddr):
        if paddr < 0 or (paddr + 1) * self.bs > self.part_len: raise Refuse(f"block {paddr} outside the APFS partition")
        return self.img.read_at(self.base + paddr * self.bs, self.bs)

    def obj(self, paddr, *types):
        """A checksummed object of one of the given types, not newer than the checkpoint."""
        b = self.raw_block(paddr)
        if not checksum_ok(b): raise Refuse(f"bad checksum in the object at block {paddr}")
        if u32(b, 24) & 0xffff not in types: raise Refuse(f"object at block {paddr} has type {u32(b, 24) & 0xffff:#x}")
        if u64(b, 16) > self.xid: raise Refuse(f"object at block {paddr} is newer than the checkpoint")
        return b

    def omap_tree(self, omap_paddr):
        return u64(self.obj(omap_paddr, OT_OMAP), 48)  # om_tree_oid (physical)

    def node_entries(self, paddr):
        """Return (is_leaf, [(key_bytes, val_bytes), ...]) for a b-tree node block."""
        n = self.obj(paddr, OT_BTREE, OT_BTREE_NODE)
        flags = u16(n, 32); nkeys = u32(n, 36)
        ts_off, ts_len = u16(n, 40), u16(n, 42)
        fixed = bool(flags & BTNODE_FIXED); leaf = bool(flags & BTNODE_LEAF); root = bool(flags & BTNODE_ROOT)
        toc = 56 + ts_off
        key_area = toc + ts_len
        val_base = self.bs - (BTREE_INFO_SZ if root else 0)
        esz = 4 if fixed else 8
        if key_area > val_base or nkeys * esz > ts_len: raise Refuse(f"b-tree node at block {paddr}: bad table of contents")
        out = []
        for i in range(nkeys):
            if fixed:
                k_off = u16(n, toc + i*4); v_off = u16(n, toc + i*4 + 2)
                k_len = 16; v_len = 16 if leaf else 8
            else:
                k_off = u16(n, toc + i*8); k_len = u16(n, toc + i*8 + 2)
                v_off = u16(n, toc + i*8 + 4); v_len = u16(n, toc + i*8 + 6)
            if key_area + k_off + k_len > val_base: raise Refuse(f"b-tree node at block {paddr}: key out of bounds")
            key = n[key_area + k_off: key_area + k_off + k_len]
            if v_off == 0xffff: val = b""
            else:
                if v_off > val_base - key_area or v_off < v_len: raise Refuse(f"b-tree node at block {paddr}: value out of bounds")
                val = n[val_base - v_off: val_base - v_off + v_len]
            out.append((key, val))
        return leaf, out

    def omap_resolve(self, tree_paddr, target_oid, depth=0):
        """Resolve a virtual oid to a physical block: the newest mapping not newer than the checkpoint."""
        if depth > 16: raise Refuse("omap b-tree too deep")
        leaf, ents = self.node_entries(tree_paddr)
        if not leaf:
            child = None
            for key, val in ents:
                if (u64(key, 0), u64(key, 8)) <= (target_oid, self.xid): child = u64(val, 0)
            if child is None: raise Refuse(f"oid {target_oid} not in omap")
            return self.omap_resolve(child, target_oid, depth + 1)
        best = None
        for key, val in ents:
            if u64(key, 0) == target_oid and u64(key, 8) <= self.xid and (best is None or u64(key, 8) >= best[0]):
                best = (u64(key, 8), u64(val, 8))
        if best is None: raise Refuse(f"oid {target_oid} not in omap")
        return best[1]

    def fs_records(self, fs_root_paddr, vol_tree):
        """Every leaf record of the volume fs-tree. It is a VIRTUAL b-tree: internal child pointers
        are virtual oids, resolved through the volume omap."""
        def walk(paddr, depth):
            if depth > 16: raise Refuse("fs-tree too deep")
            leaf, ents = self.node_entries(paddr)
            if leaf:
                yield from ents
                return
            for _, val in ents:
                yield from walk(self.omap_resolve(vol_tree, u64(val, 0)), depth + 1)
        yield from walk(fs_root_paddr, 0)

def dstream_size(val):
    """Size from the INO_EXT_TYPE_DSTREAM extended field of a j_inode_val, or None."""
    if len(val) < 96: return None
    num, _used = u16(val, 92), u16(val, 94)
    data = 96 + 4 * num
    for i in range(num):
        x_type, x_size = val[96 + 4*i], u16(val, 96 + 4*i + 2)
        if x_type == INO_EXT_TYPE_DSTREAM and data + 8 <= len(val): return u64(val, data)
        data += (x_size + 7) & ~7
    return None

def scan(img_path, log=print):
    """Return (Apfs, part_off, part_len, info) where info lists every regular file with its extents."""
    img = img_path if isinstance(img_path, Img) else Img(img_path)
    part_off, part_len = find_apfs_partition(img)
    log(f"APFS partition: offset {part_off} ({part_off//SECTOR} LBA), {part_len} bytes")
    a = Apfs(img, part_off, part_len)
    log(f"checkpoint: xid {a.xid} at block {a.nxsb_paddr} (block 0 holds xid {a.block0_xid})")
    if len(a.fs_oids) != 1: raise Refuse(f"{len(a.fs_oids)} volumes in the container (only one is served)")
    apsb = a.obj(a.omap_resolve(a.omap_tree(a.nx_omap_oid), a.fs_oids[0]), OT_FS)
    if apsb[OBJ_PHYS:OBJ_PHYS+4] != b"APSB": raise Refuse("no volume superblock")
    volname = apsb[704:960].split(b"\0")[0].decode(errors="replace")
    if not u64(apsb, 264) & APFS_FS_UNENCRYPTED: raise Refuse(f"volume {volname!r} is encrypted")
    hashed = bool(u64(apsb, 56) & (INCOMPAT_CASE_INSENSITIVE | INCOMPAT_NORMALIZATION_INSENSITIVE))
    vol_tree = a.omap_tree(u64(apsb, 128))
    fs_root = a.omap_resolve(vol_tree, u64(apsb, 136))
    log(f"volume {volname!r}: fs-tree root at block {fs_root}")

    inodes, extents, names = {}, {}, {}
    for key, val in a.fs_records(fs_root, vol_tree):
        if len(key) < 8: continue
        oid = u64(key, 0) & 0x0fffffffffffffff; rtype = u64(key, 0) >> 60
        if rtype == J_INODE and len(val) >= 92:
            inodes[oid] = {"private_id": u64(val, 8), "bsd_flags": u32(val, 68), "mode": u16(val, 80),
                           "size": dstream_size(val)}
        elif rtype == J_FILE_EXTENT and len(key) >= 16 and len(val) >= 24:
            # keyed by the data stream id (the inode's private_id, or an xattr's stream), not the inode
            extents.setdefault(oid, []).append((u64(key, 8), u64(val, 0) & 0x00ffffffffffffff, u64(val, 8), u64(val, 16)))
        elif rtype == J_DIR_REC and len(val) >= 8:
            if hashed: nlen = u32(key, 8) & 0x3ff; name = key[12:12 + nlen]
            else: nlen = u16(key, 8); name = key[10:10 + nlen]
            names[u64(val, 0)] = (oid, name.rstrip(b"\0").decode(errors="replace"))

    def path(ino, depth=0):
        if ino == ROOT_DIR_INO: return ""
        if ino not in names or depth > 64: return None
        parent = path(names[ino][0], depth + 1)
        return None if parent is None else (parent + "/" if parent else "") + names[ino][1]

    files = []; skipped = {"decmpfs": 0, "encrypted": 0}
    for ino, i in sorted(inodes.items()):
        if i["mode"] & S_IFMT != S_IFREG: continue
        p = path(ino)
        if p is None: continue                      # not reachable from the root directory
        if i["bsd_flags"] & UF_COMPRESSED:
            skipped["decmpfs"] += 1; log(f"  skip (decmpfs): {p}"); continue
        exs = sorted(extents.get(i["private_id"], []))
        if any(crypto for _, _, _, crypto in exs):
            skipped["encrypted"] += 1; log(f"  skip (encrypted): {p}"); continue
        size = i["size"] if i["size"] is not None else 0
        plan = []
        for logical, length, phys, _ in exs:
            if logical >= size or not length: continue      # preallocated past the end of the file
            if logical % a.bs or length % a.bs: raise Refuse(f"{p}: extent not block-aligned")
            if not phys: continue                           # a hole: reads as zeros
            part_rel = phys * a.bs                          # byte offset inside the APFS partition
            if part_rel + length > part_len: raise Refuse(f"{p}: extent at block {phys} runs past the APFS partition")
            plan.append({"logical": logical, "length": min(length, (size - logical + a.bs - 1) // a.bs * a.bs),
                         "phys_block": phys, "part_byte_offset": part_rel, "abs_byte_offset": part_off + part_rel})
        for e in plan: e["nblocks"] = e["length"] // a.bs
        files.append({"path": p, "inode": ino, "file_size": size, "extents": plan})
    info = {"part_off": part_off, "part_len": part_len, "block_size": a.bs, "xid": a.xid, "volume": volname,
            "blocks": {"nxsb": a.nxsb_paddr, "container_omap": a.nx_omap_oid, "fs_root": fs_root},
            "files": files, "skipped": skipped}
    return img, info

def file_bytes(img, f):
    """The file's content, read straight from its extents (holes are zeros)."""
    buf = bytearray(f["file_size"])
    for e in f["extents"]:
        n = min(e["length"], f["file_size"] - e["logical"])
        buf[e["logical"]:e["logical"] + n] = img.read_at(e["abs_byte_offset"], n)
    return bytes(buf)

def main():
    if len(sys.argv) >= 3 and sys.argv[1] == "--list":
        img, info = scan(sys.argv[2])
        for f in info["files"]:
            f["sha256"] = hashlib.sha256(file_bytes(img, f)).hexdigest()
            print(f"  {f['sha256'][:16]}  {f['file_size']:>10}  {len(f['extents']):>3} extent(s)  {f['path']}")
        print(f"{len(info['files'])} file(s); skipped: {info['skipped']['decmpfs']} decmpfs, {info['skipped']['encrypted']} encrypted")
        if len(sys.argv) > 3: json.dump(info, open(sys.argv[3], "w"), indent=2)
        return
    if len(sys.argv) != 4: raise SystemExit(__doc__ or "usage: apfs_extents.py --list <image> [<out.json>] | <image> <expected file> <plan.json>")
    img, info = scan(sys.argv[1])
    expect = open(sys.argv[2], "rb").read()
    for f in info["files"]:
        if f["file_size"] == len(expect) and file_bytes(img, f) == expect:
            print(f"=> {f['path']}: inode {f['inode']}, {len(f['extents'])} extent(s)")
            print(f"reassembled {len(expect)} bytes; sha {hashlib.sha256(expect).hexdigest()[:16]}")
            print("BYTE-EXACT MATCH")
            json.dump({"part_off": info["part_off"], "part_len": info["part_len"], "block_size": info["block_size"],
                       "xid": info["xid"], "path": f["path"], "file_size": f["file_size"], "match": True,
                       "extents": f["extents"]}, open(sys.argv[3], "w"), indent=2)
            return
    print("MISMATCH: no file on the volume has the expected bytes"); sys.exit(1)

if __name__ == "__main__":
    main()
