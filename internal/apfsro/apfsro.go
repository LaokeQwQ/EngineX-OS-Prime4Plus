// Package apfsro is a read-only APFS reader for the AZ04 shadow-ext4 driver (cmd/apfs-shadow).
//
// It lists the directory tree of one APFS volume with the physical extents of every regular file,
// from a block device or image, without the kernel or FUSE. It serves a deliberately narrow set of
// volumes and refuses everything else, because the caller maps the extents it returns into a
// kernel file system: a wrong answer would serve the wrong blocks.
//
//   - one container with 4 KiB blocks and exactly one volume, unencrypted, without snapshots;
//   - the container superblock with the highest transaction id in the checkpoint descriptor area
//     (never the copy in block 0), whose checkpoint map is complete and consistent;
//   - every object read has a valid Fletcher-64 checksum, the expected type and object id, and is
//     not newer than the checkpoint;
//   - compressed (decmpfs) files, encrypted files, symlinks and special files are skipped and counted.
//
// All sizes read from the image are bounded by Limits, so a hostile image cannot make the reader
// allocate without limit.
package apfsro

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"unicode/utf8"
)

// BlockSize is the only APFS block size the reader serves.
const BlockSize = 4096

const (
	sector       = 512
	objHdr       = 32
	btreeInfoLen = 40

	otNXSuperblock   = 0x1
	otBtree          = 0x2
	otBtreeNode      = 0x3
	otOmap           = 0xb
	otCheckpointMap  = 0xc
	otFS             = 0xd
	otFSTree         = 0xe
	objStorageMask   = 0xc0000000 // 0 = virtual, 0x80000000 = ephemeral, 0x40000000 = physical
	objPhysical      = 0x40000000
	btnodeRoot       = 0x1
	btnodeLeaf       = 0x2
	btnodeFixedKV    = 0x4
	jInode           = 3
	jFileExtent      = 8
	jDirRec          = 9
	rootDirIno       = 2
	ufCompressed     = 0x20
	inoExtDstream    = 8
	fsUnencrypted    = 0x1
	incompatCaseIns  = 0x1
	incompatNormIns  = 0x8
	nxIncompatV2     = 0x2
	cpmLast          = 0x1
	omapValDeleted   = 0x1
	modeFmt          = 0o170000
	modeReg          = 0o100000
	modeDir          = 0o040000
	modeLnk          = 0o120000
	maxNameBytes     = 255
	maxTreeDepth     = 16
	maxEphemeralSize = 64 << 20
)

// apfsPartGUID is GPT type 7C3457EF-0000-11AA-AA11-00306543ECAC as stored on disk.
var apfsPartGUID = [16]byte{0xef, 0x57, 0x34, 0x7c, 0x00, 0x00, 0xaa, 0x11, 0xaa, 0x11, 0x00, 0x30, 0x65, 0x43, 0xec, 0xac}

// Refusal says the volume is outside what the driver serves, or damaged: nothing may be mapped.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return "REFUSED: " + r.Reason }

func refuse(format string, a ...any) error { return &Refusal{fmt.Sprintf(format, a...)} }

// IsRefusal reports whether err is a Refusal (as opposed to an I/O error).
func IsRefusal(err error) bool { var r *Refusal; return errors.As(err, &r) }

// Limits bound what the reader keeps in memory.
type Limits struct {
	MaxInodes  int // files and directories
	MaxExtents int // file extents in total
	MaxNodes   int // b-tree nodes visited in total
	MaxDepth   int // directory nesting
}

// DefaultLimits is sized for a DJ library: a few hundred thousand files, about 100 MiB of memory.
func DefaultLimits() Limits {
	return Limits{MaxInodes: 250_000, MaxExtents: 2_000_000, MaxNodes: 400_000, MaxDepth: 64}
}

// Extent is a run of a file's data. Logical and Length are bytes and multiples of BlockSize; Phys
// is the first block inside the APFS partition.
type Extent struct {
	Logical, Length int64
	Phys            int64
}

// Entry is a directory or a regular file. Entries with the same Ino are hard links to one file.
type Entry struct {
	Name     string
	Dir      bool
	Ino      uint64
	Size     int64
	Mtime    int64 // nanoseconds since the Unix epoch
	Atime    int64
	Ctime    int64
	Crtime   int64
	Extents  []Extent // files: sorted, not overlapping, trimmed to Size; gaps are holes
	Children []*Entry // directories: sorted by name bytes
}

// Skipped counts what is on the volume but not served.
type Skipped struct {
	Decmpfs   int `json:"decmpfs"`
	Encrypted int `json:"encrypted"`
	Symlink   int `json:"symlink"`
	Special   int `json:"special"`
	BadName   int `json:"bad_name"`
}

// Volume is the result of Open.
type Volume struct {
	PartOff int64 // byte offset of the APFS partition in the image (0 for a partition device)
	PartLen int64
	Blocks  int64 // container size in blocks; every extent lies inside it
	XID     uint64
	Block0  uint64 // transaction id of the superblock copy in block 0
	Name    string
	UUID    [16]byte
	Root    *Entry
	Files   int // distinct regular files served
	Dirs    int // directories, the root included
	Skipped Skipped
	// Blocks of the objects the mount depends on, for tests that damage them.
	NXSBBlock, ContainerOmapBlock, VolumeBlock, FSRootBlock int64
}

func u16(b []byte, o int) uint16 { return binary.LittleEndian.Uint16(b[o:]) }
func u32(b []byte, o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
func u64(b []byte, o int) uint64 { return binary.LittleEndian.Uint64(b[o:]) }

// Fletcher64 is the APFS object checksum of a block, computed over everything after its first 8 bytes.
func Fletcher64(block []byte) uint64 {
	var s1, s2 uint64
	for i := 8; i+4 <= len(block); i += 4 {
		s1 += uint64(binary.LittleEndian.Uint32(block[i:]))
		s2 += s1
		if i&0x3ff == 0 { // keep both sums far below overflow
			s1 %= 0xffffffff
			s2 %= 0xffffffff
		}
	}
	s1 %= 0xffffffff
	s2 %= 0xffffffff
	c1 := 0xffffffff - (s1+s2)%0xffffffff
	c2 := 0xffffffff - (s1+c1)%0xffffffff
	return c2<<32 | c1
}

func checksumOK(b []byte) bool { return len(b) >= objHdr && u64(b, 0) == Fletcher64(b) }

// FindPartition returns the byte offset and length of the one APFS partition of a GPT disk image.
// An image that starts with a container superblock is an already identified partition (offset 0).
func FindPartition(r io.ReaderAt, size int64) (off, length int64, err error) {
	head := make([]byte, 2*sector)
	if size < int64(len(head)) {
		return 0, 0, refuse("image too small")
	}
	if _, err := r.ReadAt(head, 0); err != nil {
		return 0, 0, err
	}
	if string(head[objHdr:objHdr+4]) == "NXSB" {
		return 0, size, nil
	}
	hdr := head[sector:]
	if string(hdr[:8]) != "EFI PART" {
		return 0, 0, refuse("neither a GPT disk nor an APFS partition")
	}
	partLBA, n, esz := u64(hdr, 72), u32(hdr, 80), u32(hdr, 84)
	if esz < 128 || esz > 4096 || n > 1024 || partLBA > uint64(size)/sector {
		return 0, 0, refuse("implausible GPT entry table")
	}
	table := make([]byte, int(n)*int(esz))
	if int64(partLBA)*sector+int64(len(table)) > size {
		return 0, 0, refuse("GPT entry table outside the image")
	}
	if _, err := r.ReadAt(table, int64(partLBA)*sector); err != nil {
		return 0, 0, err
	}
	found := 0
	for i := 0; i < int(n); i++ {
		e := table[i*int(esz):]
		if [16]byte(e[:16]) != apfsPartGUID {
			continue
		}
		first, last := u64(e, 32), u64(e, 40)
		if first > last || last >= uint64(size)/sector {
			return 0, 0, refuse("GPT entry %d: APFS partition outside the image", i)
		}
		magic := make([]byte, 4)
		if _, err := r.ReadAt(magic, int64(first)*sector+objHdr); err != nil {
			return 0, 0, err
		}
		if string(magic) != "NXSB" {
			return 0, 0, refuse("GPT entry %d: APFS type GUID but no container superblock", i)
		}
		off, length = int64(first)*sector, int64(last-first+1)*sector
		found++
	}
	if found != 1 {
		return 0, 0, refuse("expected exactly one APFS partition, found %d", found)
	}
	return off, length, nil
}

type reader struct {
	r       io.ReaderAt
	base    int64 // partition offset
	blocks  int64 // container size in blocks
	xid     uint64
	lim     Limits
	nodes   int
	omapMem map[int64]*node // omap nodes are read again for every lookup
}

func (rd *reader) raw(paddr int64) ([]byte, error) {
	if paddr < 0 || paddr >= rd.blocks {
		return nil, refuse("block %d outside the APFS container", paddr)
	}
	b := make([]byte, BlockSize)
	if _, err := rd.r.ReadAt(b, rd.base+paddr*BlockSize); err != nil {
		return nil, fmt.Errorf("read block %d: %w", paddr, err)
	}
	return b, nil
}

// object reads a checksummed object of the given type that is not newer than the checkpoint.
// oid is the object id it must carry: its own address for a physical object.
func (rd *reader) object(paddr int64, oid uint64, types ...uint32) ([]byte, error) {
	b, err := rd.raw(paddr)
	if err != nil {
		return nil, err
	}
	if !checksumOK(b) {
		return nil, refuse("bad checksum in the object at block %d", paddr)
	}
	t := u32(b, 24) & 0xffff
	ok := false
	for _, want := range types {
		ok = ok || t == want
	}
	if !ok {
		return nil, refuse("object at block %d has type %#x", paddr, t)
	}
	if u64(b, 8) != oid {
		return nil, refuse("object at block %d has id %d, expected %d", paddr, u64(b, 8), oid)
	}
	if u64(b, 16) > rd.xid {
		return nil, refuse("object at block %d is newer than the checkpoint", paddr)
	}
	return b, nil
}

type kv struct{ k, v []byte }

type node struct {
	leaf  bool
	level uint16
	ents  []kv
}

// btnode parses a b-tree node whose table of contents, keys and values all lie inside the block.
func (rd *reader) btnode(paddr int64, oid uint64, subtype uint32) (*node, error) {
	rd.nodes++
	if rd.nodes > rd.lim.MaxNodes {
		return nil, refuse("more than %d b-tree nodes", rd.lim.MaxNodes)
	}
	n, err := rd.object(paddr, oid, otBtree, otBtreeNode)
	if err != nil {
		return nil, err
	}
	if u32(n, 28)&0xffff != subtype {
		return nil, refuse("b-tree node at block %d belongs to a tree of type %#x", paddr, u32(n, 28)&0xffff)
	}
	flags, level, nkeys := u16(n, 32), u16(n, 34), int(u32(n, 36))
	tocOff, tocLen := int(u16(n, 40)), int(u16(n, 42))
	fixed, leaf, root := flags&btnodeFixedKV != 0, flags&btnodeLeaf != 0, flags&btnodeRoot != 0
	if leaf != (level == 0) {
		return nil, refuse("b-tree node at block %d: level %d does not match its leaf flag", paddr, level)
	}
	toc := 56 + tocOff
	keyArea := toc + tocLen
	valEnd := BlockSize
	if root {
		valEnd -= btreeInfoLen
	}
	esz := 8
	if fixed {
		esz = 4
	}
	if keyArea > valEnd || nkeys > tocLen/esz {
		return nil, refuse("b-tree node at block %d: bad table of contents", paddr)
	}
	out := &node{leaf: leaf, level: level, ents: make([]kv, 0, nkeys)}
	for i := 0; i < nkeys; i++ {
		var kOff, kLen, vOff, vLen int
		if fixed {
			kOff, vOff = int(u16(n, toc+i*4)), int(u16(n, toc+i*4+2))
			kLen, vLen = 16, 16
			if !leaf {
				vLen = 8
			}
		} else {
			kOff, kLen = int(u16(n, toc+i*8)), int(u16(n, toc+i*8+2))
			vOff, vLen = int(u16(n, toc+i*8+4)), int(u16(n, toc+i*8+6))
		}
		if keyArea+kOff+kLen > valEnd {
			return nil, refuse("b-tree node at block %d: key out of bounds", paddr)
		}
		e := kv{k: n[keyArea+kOff : keyArea+kOff+kLen]}
		if vOff != 0xffff {
			if vOff > valEnd-keyArea || vOff < vLen {
				return nil, refuse("b-tree node at block %d: value out of bounds", paddr)
			}
			e.v = n[valEnd-vOff : valEnd-vOff+vLen]
		}
		out.ents = append(out.ents, e)
	}
	return out, nil
}

// omap is an object map: its b-tree root (a physical object) resolves virtual object ids.
type omap struct {
	rd   *reader
	root int64
}

func (rd *reader) openOmap(paddr int64) (*omap, error) {
	b, err := rd.object(paddr, uint64(paddr), otOmap)
	if err != nil {
		return nil, err
	}
	if u32(b, 36) != 0 { // om_snap_count
		return nil, refuse("the object map at block %d has snapshots", paddr)
	}
	return &omap{rd: rd, root: int64(u64(b, 48))}, nil
}

func (o *omap) node(paddr int64) (*node, error) {
	if n, ok := o.rd.omapMem[paddr]; ok {
		return n, nil
	}
	n, err := o.rd.btnode(paddr, uint64(paddr), otOmap)
	if err != nil {
		return nil, err
	}
	if len(o.rd.omapMem) < 4096 {
		o.rd.omapMem[paddr] = n
	}
	return n, nil
}

// resolve returns the block of a virtual object: its newest mapping not newer than the checkpoint.
func (o *omap) resolve(oid uint64) (int64, error) {
	paddr := o.root
	for depth := 0; ; depth++ {
		if depth > maxTreeDepth {
			return 0, refuse("object map too deep")
		}
		n, err := o.node(paddr)
		if err != nil {
			return 0, err
		}
		if !n.leaf {
			child := int64(-1)
			for _, e := range n.ents {
				if len(e.k) < 16 || len(e.v) < 8 {
					return 0, refuse("object map node at block %d: short entry", paddr)
				}
				if ko, kx := u64(e.k, 0), u64(e.k, 8); ko < oid || (ko == oid && kx <= o.rd.xid) {
					child = int64(u64(e.v, 0))
				}
			}
			if child < 0 {
				return 0, refuse("object %d is not in the object map", oid)
			}
			paddr = child
			continue
		}
		best, bestXID, found := int64(0), uint64(0), false
		for _, e := range n.ents {
			if len(e.k) < 16 || len(e.v) < 16 {
				return 0, refuse("object map node at block %d: short entry", paddr)
			}
			if u64(e.k, 0) == oid && u64(e.k, 8) <= o.rd.xid && (!found || u64(e.k, 8) >= bestXID) {
				if u32(e.v, 0)&omapValDeleted != 0 {
					found = false
					continue
				}
				best, bestXID, found = int64(u64(e.v, 8)), u64(e.k, 8), true
			}
		}
		if !found {
			return 0, refuse("object %d is not in the object map", oid)
		}
		return best, nil
	}
}

// checkpoint validates the checkpoint the superblock at nxsbPaddr closes: its descriptor blocks are
// checkpoint maps of the same transaction followed by the superblock itself, and every ephemeral
// object the maps name lies in the checkpoint data area and passes its checksum.
func (rd *reader) checkpoint(nxsb []byte, nxsbPaddr int64) error {
	descBlocks, dataBlocks := int64(u32(nxsb, 104)), int64(u32(nxsb, 108))
	descBase, dataBase := int64(u64(nxsb, 112)), int64(u64(nxsb, 120))
	index, length := int64(u32(nxsb, 136)), int64(u32(nxsb, 140))
	if dataBlocks&0x80000000 != 0 || dataBase < 0 || dataBlocks <= 0 || dataBase > rd.blocks || dataBlocks > rd.blocks-dataBase {
		return refuse("implausible checkpoint data area")
	}
	if length < 2 || length > descBlocks || index >= descBlocks {
		return refuse("implausible checkpoint descriptor range")
	}
	if descBase+(index+length-1)%descBlocks != nxsbPaddr {
		return refuse("the newest superblock does not close its own checkpoint")
	}
	for i := int64(0); i < length-1; i++ {
		paddr := descBase + (index+i)%descBlocks
		m, err := rd.raw(paddr)
		if err != nil {
			return err
		}
		if !checksumOK(m) || u32(m, 24)&0xffff != otCheckpointMap || u64(m, 16) != rd.xid {
			return refuse("checkpoint map at block %d is not part of checkpoint %d", paddr, rd.xid)
		}
		flags, count := u32(m, 32), int(u32(m, 36))
		if count > (BlockSize-40)/40 {
			return refuse("checkpoint map at block %d: too many entries", paddr)
		}
		if (flags&cpmLast != 0) != (i == length-2) {
			return refuse("checkpoint map at block %d: the last-map flag is misplaced", paddr)
		}
		for j := 0; j < count; j++ {
			e := m[40+j*40:]
			typ, size, oid, at := u32(e, 0), int64(u32(e, 8)), u64(e, 24), int64(u64(e, 32))
			if size <= 0 || size%BlockSize != 0 || size > maxEphemeralSize || at < dataBase || at >= dataBase+dataBlocks {
				return refuse("checkpoint map at block %d: entry %d is outside the data area", paddr, j)
			}
			obj := make([]byte, 0, size)
			for k := int64(0); k < size/BlockSize; k++ { // the data area is a ring
				b, err := rd.raw(dataBase + (at-dataBase+k)%dataBlocks)
				if err != nil {
					return err
				}
				obj = append(obj, b...)
			}
			if !checksumOK(obj) || u64(obj, 8) != oid || u64(obj, 16) > rd.xid || u32(obj, 24)&0xffff != typ&0xffff {
				return refuse("checkpoint %d: the ephemeral object %d at block %d is damaged", rd.xid, oid, at)
			}
		}
	}
	return nil
}

type inode struct {
	privateID                   uint64
	mode                        uint16
	bsdFlags                    uint32
	size                        int64
	mtime, atime, ctime, crtime int64
	seen                        bool
}

type drec struct {
	parent, child uint64
	name          string
}

type rawExtent struct {
	logical, length, phys int64
	crypto                bool
}

// dstreamSize returns the size in the data-stream extended field of an inode record, or 0.
func dstreamSize(v []byte) int64 {
	if len(v) < 96 {
		return 0
	}
	num := int(u16(v, 92))
	if num > (len(v)-96)/4 {
		return 0
	}
	data := 96 + 4*num
	for i := 0; i < num; i++ {
		xtype, xsize := v[96+4*i], int(u16(v, 96+4*i+2))
		if data > len(v)-xsize {
			return 0
		}
		if xtype == inoExtDstream {
			if xsize < 8 {
				return 0
			}
			if s := u64(v, data); s < 1<<62 {
				return int64(s)
			}
			return 0
		}
		data += (xsize + 7) &^ 7
	}
	return 0
}

// Open reads the APFS volume in r (a GPT disk image or an APFS partition of the given size).
func Open(r io.ReaderAt, size int64, lim Limits) (*Volume, error) {
	partOff, partLen, err := FindPartition(r, size)
	if err != nil {
		return nil, err
	}
	// Block 0 only locates the checkpoint descriptor area. Its copy of the superblock can be older
	// than the current one, so nothing else is taken from it.
	b0 := make([]byte, BlockSize)
	if partLen < 2*BlockSize {
		return nil, refuse("APFS partition too small")
	}
	if _, err := r.ReadAt(b0, partOff); err != nil {
		return nil, err
	}
	if string(b0[objHdr:objHdr+4]) != "NXSB" || !checksumOK(b0) {
		return nil, refuse("block 0 is not a valid container superblock")
	}
	if u32(b0, 36) != BlockSize {
		return nil, refuse("block size %d (only %d is served)", u32(b0, 36), BlockSize)
	}
	descBlocks, descBase := u32(b0, 104), u64(b0, 112)
	if descBlocks&0x80000000 != 0 || descBase>>63 != 0 {
		return nil, refuse("non-contiguous checkpoint descriptor area")
	}
	if descBlocks == 0 || descBlocks > 4096 || uint64(descBlocks) > uint64(partLen/BlockSize) || descBase > uint64(partLen/BlockSize)-uint64(descBlocks) {
		return nil, refuse("implausible checkpoint descriptor area")
	}
	rd := &reader{r: r, base: partOff, blocks: partLen / BlockSize, lim: lim, omapMem: map[int64]*node{}}
	var nxsb []byte
	nxsbPaddr, badXID, haveBad := int64(0), uint64(0), false
	for i := int64(0); i < int64(descBlocks); i++ {
		b, err := rd.raw(int64(descBase) + i)
		if err != nil {
			return nil, err
		}
		if string(b[objHdr:objHdr+4]) != "NXSB" || u32(b, 24)&0xffff != otNXSuperblock {
			continue
		}
		xid := u64(b, 16)
		if !checksumOK(b) {
			if !haveBad || xid > badXID {
				badXID, haveBad = xid, true
			}
			continue
		}
		if nxsb == nil || xid > u64(nxsb, 16) {
			nxsb, nxsbPaddr = b, int64(descBase)+i
		}
	}
	if nxsb == nil {
		return nil, refuse("no valid container superblock in the checkpoint descriptor area")
	}
	rd.xid = u64(nxsb, 16)
	if haveBad && badXID > rd.xid {
		return nil, refuse("the newest container superblock (xid %d) fails its checksum", badXID)
	}
	if u32(nxsb, 36) != BlockSize || u32(nxsb, 104) != descBlocks || u64(nxsb, 112) != descBase {
		return nil, refuse("the container geometry changed between checkpoints")
	}
	blocks := u64(nxsb, 40)
	if blocks < 16 || blocks > uint64(partLen/BlockSize) {
		return nil, refuse("the container is larger than its partition")
	}
	rd.blocks = int64(blocks)
	if inc := u64(nxsb, 64); inc != nxIncompatV2 {
		return nil, refuse("container incompatible features %#x (Fusion or an unknown format)", inc)
	}
	if err := rd.checkpoint(nxsb, nxsbPaddr); err != nil {
		return nil, err
	}
	maxFS := int(u32(nxsb, 180))
	if maxFS > 100 {
		maxFS = 100
	}
	var fsOIDs []uint64
	for i := 0; i < maxFS; i++ {
		if o := u64(nxsb, 184+8*i); o != 0 {
			fsOIDs = append(fsOIDs, o)
		}
	}
	if len(fsOIDs) != 1 {
		return nil, refuse("%d volumes in the container (only one is served)", len(fsOIDs))
	}
	vol := &Volume{PartOff: partOff, PartLen: partLen, Blocks: rd.blocks, XID: rd.xid, Block0: u64(b0, 16), NXSBBlock: nxsbPaddr}
	vol.ContainerOmapBlock = int64(u64(nxsb, 160))
	cOmap, err := rd.openOmap(vol.ContainerOmapBlock)
	if err != nil {
		return nil, err
	}
	if vol.VolumeBlock, err = cOmap.resolve(fsOIDs[0]); err != nil {
		return nil, err
	}
	apsb, err := rd.object(vol.VolumeBlock, fsOIDs[0], otFS)
	if err != nil {
		return nil, err
	}
	if string(apsb[objHdr:objHdr+4]) != "APSB" {
		return nil, refuse("no volume superblock")
	}
	name := apsb[704:960]
	for i, c := range name {
		if c == 0 {
			name = name[:i]
			break
		}
	}
	vol.Name = string(name)
	copy(vol.UUID[:], apsb[240:256])
	if u64(apsb, 264)&fsUnencrypted == 0 {
		return nil, refuse("volume %q is encrypted", vol.Name)
	}
	incompat := u64(apsb, 56)
	if incompat&^(incompatCaseIns|incompatNormIns) != 0 {
		return nil, refuse("volume %q has incompatible features %#x (sealed, snapshots or an incomplete restore)", vol.Name, incompat)
	}
	if u64(apsb, 216) != 0 || u64(apsb, 160) != 0 || u64(apsb, 168) != 0 {
		return nil, refuse("volume %q has snapshots or a pending revert", vol.Name)
	}
	if t := u32(apsb, 116); t&objStorageMask != 0 || t&0xffff != otBtree {
		return nil, refuse("volume %q: the file-system tree is not a virtual b-tree", vol.Name)
	}
	hashed := incompat&(incompatCaseIns|incompatNormIns) != 0
	vOmap, err := rd.openOmap(int64(u64(apsb, 128)))
	if err != nil {
		return nil, err
	}
	rootOID := u64(apsb, 136)
	if vol.FSRootBlock, err = vOmap.resolve(rootOID); err != nil {
		return nil, err
	}

	inodes := map[uint64]*inode{}
	extents := map[uint64][]rawExtent{}
	var drecs []drec
	nExtents := 0
	record := func(k, v []byte) error {
		if len(k) < 8 {
			return nil
		}
		oid, typ := u64(k, 0)&0x0fffffffffffffff, u64(k, 0)>>60
		switch {
		case typ == jInode && len(v) >= 92:
			if len(inodes) >= lim.MaxInodes {
				return refuse("more than %d files and directories", lim.MaxInodes)
			}
			inodes[oid] = &inode{privateID: u64(v, 8), mode: u16(v, 80), bsdFlags: u32(v, 68), size: dstreamSize(v),
				crtime: int64(u64(v, 16)), mtime: int64(u64(v, 24)), ctime: int64(u64(v, 32)), atime: int64(u64(v, 40))}
		case typ == jFileExtent && len(k) >= 16 && len(v) >= 24:
			if nExtents++; nExtents > lim.MaxExtents {
				return refuse("more than %d file extents", lim.MaxExtents)
			}
			logical, length, phys := u64(k, 8), u64(v, 0)&0x00ffffffffffffff, u64(v, 8)
			if logical >= 1<<62 || phys >= 1<<62 {
				return refuse("file extent of stream %d is out of range", oid)
			}
			// keyed by the data-stream id (the inode's private id, or an xattr's stream), not the inode
			extents[oid] = append(extents[oid], rawExtent{int64(logical), int64(length), int64(phys), u64(v, 16) != 0})
		case typ == jDirRec && len(v) >= 8:
			var nm []byte
			if hashed {
				if len(k) < 12 {
					return refuse("directory record of %d is too short", oid)
				}
				n := int(u32(k, 8) & 0x3ff)
				if 12+n > len(k) {
					return refuse("directory record of %d: name out of bounds", oid)
				}
				nm = k[12 : 12+n]
			} else {
				if len(k) < 10 {
					return refuse("directory record of %d is too short", oid)
				}
				n := int(u16(k, 8))
				if 10+n > len(k) {
					return refuse("directory record of %d: name out of bounds", oid)
				}
				nm = k[10 : 10+n]
			}
			for len(nm) > 0 && nm[len(nm)-1] == 0 {
				nm = nm[:len(nm)-1]
			}
			if len(drecs) >= 2*lim.MaxInodes {
				return refuse("more than %d directory entries", 2*lim.MaxInodes)
			}
			drecs = append(drecs, drec{parent: oid, child: u64(v, 0), name: string(nm)})
		}
		return nil
	}
	// The file-system tree is a virtual b-tree: child pointers are object ids in the volume's object map.
	var walk func(paddr int64, oid uint64, depth int, level int) error
	walk = func(paddr int64, oid uint64, depth, level int) error {
		if depth > maxTreeDepth {
			return refuse("file-system tree too deep")
		}
		n, err := rd.btnode(paddr, oid, otFSTree)
		if err != nil {
			return err
		}
		if level >= 0 && int(n.level) != level {
			return refuse("file-system tree node at block %d is at the wrong level", paddr)
		}
		for _, e := range n.ents {
			if n.leaf {
				if err := record(e.k, e.v); err != nil {
					return err
				}
				continue
			}
			if len(e.v) < 8 {
				return refuse("file-system tree node at block %d: short child pointer", paddr)
			}
			child := u64(e.v, 0)
			cp, err := vOmap.resolve(child)
			if err != nil {
				return err
			}
			if err := walk(cp, child, depth+1, int(n.level)-1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(vol.FSRootBlock, rootOID, 0, -1); err != nil {
		return nil, err
	}

	if in := inodes[rootDirIno]; in == nil || in.mode&modeFmt != modeDir {
		return nil, refuse("volume %q has no root directory", vol.Name)
	}
	children := map[uint64][]drec{}
	for _, d := range drecs {
		children[d.parent] = append(children[d.parent], d)
	}
	files := map[uint64][]Extent{} // extents of each served file, built once per inode
	var build func(ino uint64, name string, depth int) (*Entry, error)
	build = func(ino uint64, name string, depth int) (*Entry, error) {
		in := inodes[ino]
		e := &Entry{Name: name, Dir: true, Ino: ino, Mtime: in.mtime, Atime: in.atime, Ctime: in.ctime, Crtime: in.crtime}
		if in.seen {
			return nil, refuse("directory %d is linked twice", ino)
		}
		in.seen = true
		vol.Dirs++
		for _, d := range children[ino] {
			ci := inodes[d.child]
			if ci == nil {
				return nil, refuse("directory entry %q of %d names a missing inode %d", d.name, ino, d.child)
			}
			if !nameOK(d.name) {
				vol.Skipped.BadName++
				continue
			}
			switch ci.mode & modeFmt {
			case modeDir:
				if depth+1 > lim.MaxDepth {
					return nil, refuse("directories nested deeper than %d", lim.MaxDepth)
				}
				c, err := build(d.child, d.name, depth+1)
				if err != nil {
					return nil, err
				}
				e.Children = append(e.Children, c)
			case modeReg:
				exts, served := files[d.child]
				if !served {
					if ci.seen { // an earlier name of this file was skipped
						continue
					}
					ci.seen = true
					if ci.bsdFlags&ufCompressed != 0 {
						vol.Skipped.Decmpfs++
						continue
					}
					raw := extents[ci.privateID]
					enc := false
					for _, x := range raw {
						enc = enc || x.crypto
					}
					if enc {
						vol.Skipped.Encrypted++
						continue
					}
					var err error
					if exts, err = planExtents(raw, ci.size, rd.blocks, d.name); err != nil {
						return nil, err
					}
					files[d.child] = exts
					vol.Files++
				}
				e.Children = append(e.Children, &Entry{Name: d.name, Ino: d.child, Size: ci.size, Extents: exts,
					Mtime: ci.mtime, Atime: ci.atime, Ctime: ci.ctime, Crtime: ci.crtime})
			case modeLnk:
				vol.Skipped.Symlink++
			default:
				vol.Skipped.Special++
			}
		}
		sort.Slice(e.Children, func(i, j int) bool { return e.Children[i].Name < e.Children[j].Name })
		for i := 1; i < len(e.Children); i++ {
			if e.Children[i].Name == e.Children[i-1].Name {
				return nil, refuse("directory %d has two entries named %q", ino, e.Children[i].Name)
			}
		}
		return e, nil
	}
	if vol.Root, err = build(rootDirIno, "", 0); err != nil {
		return nil, err
	}
	return vol, nil
}

// nameOK accepts what ext4 can store unchanged: 1 to 255 bytes of valid UTF-8 without '/' or NUL.
// The bytes are kept as they are on the volume (APFS preserves the normalization form it was given).
func nameOK(s string) bool {
	if len(s) == 0 || len(s) > maxNameBytes || s == "." || s == ".." || !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '/' || s[i] == 0 {
			return false
		}
	}
	return true
}

// planExtents checks a file's extents against its size and the container, and returns the ones
// that hold data: sorted, block-aligned, not overlapping, inside the container, trimmed to size.
func planExtents(raw []rawExtent, size, blocks int64, name string) ([]Extent, error) {
	sort.Slice(raw, func(i, j int) bool { return raw[i].logical < raw[j].logical })
	var out []Extent
	end := int64(0)
	for _, x := range raw {
		if x.length == 0 {
			continue
		}
		if x.logical < 0 || x.length < 0 || x.logical%BlockSize != 0 || x.length%BlockSize != 0 {
			return nil, refuse("%q: extent not block-aligned", name)
		}
		if x.logical < end {
			return nil, refuse("%q: overlapping extents", name)
		}
		if x.length > math.MaxInt64-x.logical {
			return nil, refuse("%q: extent out of range", name)
		}
		end = x.logical + x.length
		if x.phys == 0 { // a hole: reads as zeros, may be longer than the container
			continue
		}
		if x.length > blocks*BlockSize {
			return nil, refuse("%q: extent longer than the container", name)
		}
		if x.logical >= size { // preallocated past the end of the file
			continue
		}
		if x.phys >= blocks || x.length/BlockSize > blocks-x.phys {
			return nil, refuse("%q: extent at block %d runs past the container", name, x.phys)
		}
		length := x.length
		if max := (size - x.logical + BlockSize - 1) / BlockSize * BlockSize; length > max {
			length = max
		}
		out = append(out, Extent{Logical: x.logical, Length: length, Phys: x.phys})
	}
	return out, nil
}

// ReadFile writes the content of a file entry to w, straight from its extents (holes are zeros).
func (v *Volume) ReadFile(r io.ReaderAt, e *Entry, w io.Writer) error {
	pos := int64(0)
	zero := make([]byte, 1<<16)
	buf := make([]byte, 1<<20)
	pad := func(to int64) error {
		for pos < to {
			n := to - pos
			if n > int64(len(zero)) {
				n = int64(len(zero))
			}
			if _, err := w.Write(zero[:n]); err != nil {
				return err
			}
			pos += n
		}
		return nil
	}
	for _, x := range e.Extents {
		if err := pad(x.Logical); err != nil {
			return err
		}
		end := x.Logical + x.Length
		if end > e.Size {
			end = e.Size
		}
		for pos < end {
			n := end - pos
			if n > int64(len(buf)) {
				n = int64(len(buf))
			}
			if _, err := r.ReadAt(buf[:n], v.PartOff+x.Phys*BlockSize+(pos-x.Logical)); err != nil {
				return err
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			pos += n
		}
	}
	return pad(e.Size)
}

// Walk calls fn for every entry below the root with its path, parents first.
func (v *Volume) Walk(fn func(path string, e *Entry)) {
	var rec func(prefix string, d *Entry)
	rec = func(prefix string, d *Entry) {
		for _, c := range d.Children {
			p := prefix + c.Name
			fn(p, c)
			if c.Dir {
				rec(p+"/", c)
			}
		}
	}
	rec("", v.Root)
}
