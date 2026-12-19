// Package apfstest builds small synthetic APFS containers for tests: enough structure for
// internal/apfsro to read (two checkpoints, checkpoint maps, object maps, a multi-level file-system
// tree), with every block checksummed. Tests damage a copy and seal it again to reach the checks
// behind the checksum. File data is not stored: block n of the data region reads as Pattern(n).
package apfstest

import (
	"encoding/binary"
	"sort"
	"strings"
)

const (
	BS       = 4096
	XID      = 10 // the newest checkpoint; block 0 holds the older one (XID-1)
	fsOID    = 1026
	rootOID  = 1027 // the file-system tree root
	firstOID = 1100
	firstIno = 16
)

// Entry is one file or directory. Parent directories are created as needed.
type Entry struct {
	Path     string
	Dir      bool
	Size     int64
	Frag     int    // number of extents (default 1); they are never adjacent
	Hole     bool   // leave the second extent of a fragmented file unmapped
	LinkTo   string // a second name for an existing file
	Mode     uint16 // 0 = regular file or directory
	BSDFlags uint32
	Crypto   bool // extents carry a crypto id
	Mtime    int64
}

// Image is a synthetic container. Meta holds every metadata block; the data region is virtual.
type Image struct {
	Meta   []byte
	Blocks int64
	// Blocks of the objects a mount depends on.
	NXSB, OldNXSB, CPM, Ephemeral, COmap, COmapRoot, APSB, VOmap, FSRoot int64
	Files                                                                map[string][][2]int64 // path -> (first block, count) per extent, 0 = hole
	Sizes                                                                map[string]int64
}

func fletcher(b []byte) uint64 {
	var s1, s2 uint64
	for i := 8; i+4 <= len(b); i += 4 {
		s1 = (s1 + uint64(binary.LittleEndian.Uint32(b[i:]))) % 0xffffffff
		s2 = (s2 + s1) % 0xffffffff
	}
	c1 := 0xffffffff - (s1+s2)%0xffffffff
	c2 := 0xffffffff - (s1+c1)%0xffffffff
	return c2<<32 | c1
}

// Pattern is the content of data block n.
func Pattern(n int64) []byte {
	b := make([]byte, BS)
	for i := 0; i < BS; i += 8 {
		binary.LittleEndian.PutUint64(b[i:], uint64(n)*0x9e3779b97f4a7c15+uint64(i))
	}
	return b
}

// Block returns metadata block n (a slice into Meta).
func (im *Image) Block(n int64) []byte { return im.Meta[n*BS : (n+1)*BS] }

// Seal recomputes the checksum of metadata block n after a test changed it.
func (im *Image) Seal(n int64) { b := im.Block(n); binary.LittleEndian.PutUint64(b, fletcher(b)) }

// Size is the size of the partition in bytes.
func (im *Image) Size() int64 { return im.Blocks * BS }

func (im *Image) ReadAt(p []byte, off int64) (int, error) {
	for i := 0; i < len(p); {
		blk, in := (off+int64(i))/BS, int((off+int64(i))%BS)
		var src []byte
		if (blk+1)*BS <= int64(len(im.Meta)) {
			src = im.Block(blk)
		} else {
			src = Pattern(blk)
		}
		i += copy(p[i:], src[in:])
	}
	return len(p), nil
}

// Content is what a file must read as.
func (im *Image) Content(path string) []byte {
	var out []byte
	for _, e := range im.Files[path] {
		for i := int64(0); i < e[1]; i++ {
			if e[0] == 0 {
				out = append(out, make([]byte, BS)...)
			} else {
				out = append(out, Pattern(e[0]+i)...)
			}
		}
	}
	for int64(len(out)) < im.Sizes[path] {
		out = append(out, 0)
	}
	return out[:im.Sizes[path]]
}

// Clone returns an independent copy for a test to damage.
func (im *Image) Clone() *Image {
	c := *im
	c.Meta = append([]byte(nil), im.Meta...)
	return &c
}

type kv struct{ k, v []byte }

type builder struct {
	meta    []byte
	nextOID uint64
	vomap   []kv // volume object map entries: (oid, xid) -> paddr
}

func (b *builder) alloc() (int64, []byte) {
	n := int64(len(b.meta) / BS)
	b.meta = append(b.meta, make([]byte, BS)...)
	return n, b.meta[n*BS:]
}

func header(blk []byte, oid, xid uint64, typ, subtype uint32) {
	binary.LittleEndian.PutUint64(blk[8:], oid)
	binary.LittleEndian.PutUint64(blk[16:], xid)
	binary.LittleEndian.PutUint32(blk[24:], typ)
	binary.LittleEndian.PutUint32(blk[28:], subtype)
}

func le64(v ...uint64) []byte {
	out := make([]byte, 8*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint64(out[8*i:], x)
	}
	return out
}

// tree packs sorted entries into b-tree nodes and returns the root's block. A virtual tree (the
// file-system tree) names children by object id and records every node in the volume object map; a
// physical one (an object map) names them by block.
func (b *builder) tree(ents []kv, subtype uint32, virtual, fixed bool, rootID uint64) int64 {
	esz, most := 8, 40
	if fixed {
		esz, most = 4, 100
	}
	put := func(part []kv, level uint16, root bool) (int64, uint64) {
		paddr, blk := b.alloc()
		tocLen := len(part) * esz
		keyArea, valEnd := 56+tocLen, BS
		if root {
			valEnd -= 40 // the tree info
		}
		ko, vo := 0, 0
		for j, e := range part {
			copy(blk[keyArea+ko:], e.k)
			vo += len(e.v)
			copy(blk[valEnd-vo:], e.v)
			t := blk[56+j*esz:]
			binary.LittleEndian.PutUint16(t[0:], uint16(ko))
			if fixed {
				binary.LittleEndian.PutUint16(t[2:], uint16(vo))
			} else {
				binary.LittleEndian.PutUint16(t[2:], uint16(len(e.k)))
				binary.LittleEndian.PutUint16(t[4:], uint16(vo))
				binary.LittleEndian.PutUint16(t[6:], uint16(len(e.v)))
			}
			ko += len(e.k)
		}
		flags, typ, oid := uint16(0), uint32(0x3), uint64(paddr)
		if root {
			flags, typ = 0x1, 0x2
		}
		if level == 0 {
			flags |= 0x2
		}
		if fixed {
			flags |= 0x4
		}
		binary.LittleEndian.PutUint16(blk[32:], flags)
		binary.LittleEndian.PutUint16(blk[34:], level)
		binary.LittleEndian.PutUint32(blk[36:], uint32(len(part)))
		binary.LittleEndian.PutUint16(blk[42:], uint16(tocLen))
		if virtual {
			oid = rootID
			if !root {
				oid = b.nextOID
				b.nextOID++
			}
			b.vomap = append(b.vomap, kv{le64(oid, XID), le64(uint64(BS)<<32, uint64(paddr))})
		} else {
			typ |= 0x40000000
		}
		header(blk, oid, XID, typ, subtype)
		return paddr, oid
	}
	for level := uint16(0); ; level++ {
		var parts [][]kv
		for i := 0; i < len(ents); {
			used, n := 0, 0
			for j := i; j < len(ents) && n < most; j++ {
				need := esz + len(ents[j].k) + len(ents[j].v)
				if 56+used+need > BS-40 {
					break
				}
				used, n = used+need, n+1
			}
			if n == 0 {
				panic("apfstest: record does not fit a node")
			}
			parts = append(parts, ents[i:i+n])
			i += n
		}
		if len(parts) <= 1 {
			var part []kv
			if len(parts) == 1 {
				part = parts[0]
			}
			paddr, _ := put(part, level, true)
			return paddr
		}
		var up []kv
		for _, part := range parts {
			paddr, oid := put(part, level, false)
			child := uint64(paddr)
			if virtual {
				child = oid
			}
			up = append(up, kv{part[0].k, le64(child)})
		}
		ents = up
	}
}

func hashedName(name string) []byte {
	out := make([]byte, 4, 4+len(name)+1)
	binary.LittleEndian.PutUint32(out, uint32(len(name)+1)|0x12345<<10)
	return append(append(out, name...), 0)
}

// New builds a container holding entries. It always carries two checkpoints, and block 0 is a copy
// of the older superblock.
func New(entries []Entry) *Image {
	b := &builder{nextOID: firstOID}
	im := &Image{Files: map[string][][2]int64{}, Sizes: map[string]int64{}}
	// Fixed front: block 0, 8 descriptor blocks (1..8), 4 data blocks (9..12).
	b.meta = make([]byte, 13*BS)

	type inode struct {
		ino, parent uint64
		mode        uint16
		flags       uint32
		size        int64
		mtime       int64
	}
	inodes := map[string]*inode{"": {ino: 2, parent: 1, mode: 0o040755}}
	var order []string
	nextIno := uint64(firstIno)
	var mkdir func(p string) *inode
	mkdir = func(p string) *inode {
		if in, ok := inodes[p]; ok {
			return in
		}
		parent, _ := splitPath(p)
		in := &inode{ino: nextIno, parent: mkdir(parent).ino, mode: 0o040755}
		nextIno++
		inodes[p] = in
		order = append(order, p)
		return in
	}
	type link struct {
		parent uint64
		name   string
		ino    uint64
		dir    bool
	}
	var links []link
	var recs []kv
	// Data blocks are handed out past the metadata; the metadata size is not known yet, so extents
	// are numbered from a base that is fixed up at the end.
	type pending struct {
		path string
		e    Entry
		in   *inode
	}
	var files []pending
	for _, e := range entries {
		parent, name := splitPath(e.Path)
		p := mkdir(parent)
		if e.LinkTo != "" {
			links = append(links, link{p.ino, name, inodes[e.LinkTo].ino, false})
			continue
		}
		if e.Dir {
			in := mkdir(e.Path)
			in.mtime = e.Mtime
			continue
		}
		mode := e.Mode
		if mode == 0 {
			mode = 0o100644
		}
		in := &inode{ino: nextIno, parent: p.ino, mode: mode, flags: e.BSDFlags, size: e.Size, mtime: e.Mtime}
		nextIno++
		inodes[e.Path] = in
		order = append(order, e.Path)
		files = append(files, pending{e.Path, e, in})
	}
	for _, p := range order {
		parent, name := splitPath(p)
		in := inodes[p]
		links = append(links, link{inodes[parent].ino, name, in.ino, in.mode&0o170000 == 0o040000})
	}
	// Reserve the metadata: a generous bound, so data blocks can be numbered now.
	dataBase := int64(64 + len(entries)/5)
	next := dataBase
	for _, f := range files {
		blocks := (f.e.Size + BS - 1) / BS
		frag := f.e.Frag
		if frag < 1 {
			frag = 1
		}
		if int64(frag) > blocks {
			frag = int(blocks)
		}
		logical := int64(0)
		for i := 0; i < frag; i++ {
			n := blocks / int64(frag)
			if i == frag-1 {
				n = blocks - logical
			}
			phys := next
			next += n + 1 // a gap, so extents are never adjacent
			crypto := uint64(0)
			if f.e.Crypto {
				crypto = 5
			}
			if f.e.Hole && i == 1 {
				phys = 0
			}
			recs = append(recs, kv{le64(f.in.ino|8<<60, uint64(logical*BS)), le64(uint64(n*BS), uint64(phys), crypto)})
			im.Files[f.path] = append(im.Files[f.path], [2]int64{phys, n})
			logical += n
		}
		im.Sizes[f.path] = f.e.Size
	}
	for _, in := range inodes {
		v := make([]byte, 140)
		binary.LittleEndian.PutUint64(v[0:], in.parent)
		binary.LittleEndian.PutUint64(v[8:], in.ino)
		for _, o := range []int{16, 24, 32, 40} {
			binary.LittleEndian.PutUint64(v[o:], uint64(in.mtime))
		}
		binary.LittleEndian.PutUint32(v[68:], in.flags)
		binary.LittleEndian.PutUint16(v[80:], in.mode)
		binary.LittleEndian.PutUint16(v[92:], 1)
		binary.LittleEndian.PutUint16(v[94:], 40)
		v[96], v[97] = 8, 0x20
		binary.LittleEndian.PutUint16(v[98:], 40)
		binary.LittleEndian.PutUint64(v[100:], uint64(in.size))
		recs = append(recs, kv{le64(in.ino | 3<<60), v})
	}
	for _, l := range links {
		flags := uint64(8) // DT_REG
		if l.dir {
			flags = 4
		}
		recs = append(recs, kv{append(le64(l.parent|9<<60), hashedName(l.name)...), append(le64(l.ino, 0), byte(flags), 0)})
	}
	sort.SliceStable(recs, func(i, j int) bool {
		a, c := binary.LittleEndian.Uint64(recs[i].k), binary.LittleEndian.Uint64(recs[j].k)
		ao, co := a&0x0fffffffffffffff, c&0x0fffffffffffffff
		if ao != co {
			return ao < co
		}
		if a>>60 != c>>60 {
			return a>>60 < c>>60
		}
		return string(recs[i].k[8:]) < string(recs[j].k[8:])
	})

	im.FSRoot = b.tree(recs, 0xe, true, false, rootOID)
	sort.Slice(b.vomap, func(i, j int) bool {
		return binary.LittleEndian.Uint64(b.vomap[i].k) < binary.LittleEndian.Uint64(b.vomap[j].k)
	})
	voRoot := b.tree(b.vomap, 0xb, false, true, 0)
	var blk []byte
	im.VOmap, blk = b.alloc()
	header(blk, uint64(im.VOmap), XID, 0x4000000b, 0)
	binary.LittleEndian.PutUint32(blk[40:], 0x40000002)
	binary.LittleEndian.PutUint64(blk[48:], uint64(voRoot))

	im.APSB, blk = b.alloc()
	header(blk, fsOID, XID, 0xd, 0)
	copy(blk[32:], "APSB")
	binary.LittleEndian.PutUint64(blk[56:], 0x1) // case-insensitive: hashed directory records
	binary.LittleEndian.PutUint32(blk[116:], 0x2)
	binary.LittleEndian.PutUint64(blk[128:], uint64(im.VOmap))
	binary.LittleEndian.PutUint64(blk[136:], rootOID)
	for i := 0; i < 16; i++ {
		blk[240+i] = byte(0xa0 + i)
	}
	binary.LittleEndian.PutUint64(blk[264:], 0x1) // unencrypted
	copy(blk[704:], "SYNTH")

	im.COmapRoot = b.tree([]kv{{le64(fsOID, XID), le64(uint64(BS)<<32, uint64(im.APSB))}}, 0xb, false, true, 0)
	im.COmap, blk = b.alloc()
	header(blk, uint64(im.COmap), XID, 0x4000000b, 0)
	binary.LittleEndian.PutUint32(blk[40:], 0x40000002)
	binary.LittleEndian.PutUint64(blk[48:], uint64(im.COmapRoot))

	if int64(len(b.meta)/BS) > dataBase {
		panic("apfstest: metadata estimate too small")
	}
	b.meta = append(b.meta, make([]byte, int(dataBase)*BS-len(b.meta))...)
	im.Meta = b.meta
	im.Blocks = next + 16
	if im.Blocks < dataBase+16 {
		im.Blocks = dataBase + 16
	}
	// Two checkpoints in the descriptor ring: xid 9 at index 0-1, xid 10 at index 2-3.
	for i, xid := range []uint64{XID - 1, XID} {
		eph := int64(9 + i)
		header(im.Block(eph), 1025, xid, 0x80000005, 0)
		cpm := int64(1 + 2*i)
		m := im.Block(cpm)
		header(m, uint64(cpm), xid, 0x4000000c, 0)
		binary.LittleEndian.PutUint32(m[32:], 1) // the last map of its checkpoint
		binary.LittleEndian.PutUint32(m[36:], 1)
		binary.LittleEndian.PutUint32(m[40:], 0x80000005)
		binary.LittleEndian.PutUint32(m[48:], BS)
		binary.LittleEndian.PutUint64(m[64:], 1025)
		binary.LittleEndian.PutUint64(m[72:], uint64(eph))
		sb := im.Block(cpm + 1)
		header(sb, 1, xid, 0x80000001, 0)
		copy(sb[32:], "NXSB")
		binary.LittleEndian.PutUint32(sb[36:], BS)
		binary.LittleEndian.PutUint64(sb[40:], uint64(im.Blocks))
		binary.LittleEndian.PutUint64(sb[64:], 0x2)
		binary.LittleEndian.PutUint32(sb[104:], 8)
		binary.LittleEndian.PutUint32(sb[108:], 4)
		binary.LittleEndian.PutUint64(sb[112:], 1)
		binary.LittleEndian.PutUint64(sb[120:], 9)
		binary.LittleEndian.PutUint32(sb[136:], uint32(2*i))
		binary.LittleEndian.PutUint32(sb[140:], 2)
		binary.LittleEndian.PutUint32(sb[144:], uint32(i))
		binary.LittleEndian.PutUint32(sb[148:], 1)
		binary.LittleEndian.PutUint64(sb[160:], uint64(im.COmap))
		binary.LittleEndian.PutUint32(sb[180:], 100)
		binary.LittleEndian.PutUint64(sb[184:], fsOID)
		if i == 0 {
			im.OldNXSB = cpm + 1
			copy(im.Block(0), sb)
		} else {
			im.CPM, im.Ephemeral, im.NXSB = cpm, eph, cpm+1
		}
	}
	for n := int64(0); n < int64(len(im.Meta)/BS); n++ {
		if blk := im.Block(n); binary.LittleEndian.Uint32(blk[24:]) != 0 {
			im.Seal(n)
		}
	}
	return im
}

func splitPath(p string) (parent, name string) {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i], p[i+1:]
	}
	return "", p
}
