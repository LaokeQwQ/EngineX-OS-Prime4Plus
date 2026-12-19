// Package shadowext4 writes the metadata of a read-only ext4 file system whose file data lives on
// another device.
//
// The kernel sees one block device of TotalBlocks blocks: the first MetaBlocks blocks come from the
// image this package writes, the next DataBlocks blocks are the foreign device (for cmd/apfs-shadow,
// the APFS container on the stick), glued together with dm-linear. Every regular file's extents point
// into the foreign region, so no file data is copied. The image holds only the superblock, the group
// descriptors, the bitmaps, the inode tables, the directories and the extent-tree blocks.
//
// Layout rules the kernel enforces, found with the prototype (prototypes/apfs-shadow-ext4):
//   - the file system covers the whole device, so no extent points past its end;
//   - no block group keeps metadata in the foreign region: flex_bg lets all bitmaps and inode tables
//     sit at the front, and sparse_super2 without backups removes the superblock copies.
//
// The image is marked read-only in its own superblock (the read-only and shared-blocks features), so
// the kernel refuses a read-write mount whatever the mount options say. There is no journal.
package shadowext4

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"time"
)

const (
	BlockSize       = 4096
	blocksPerGroup  = 8 * BlockSize
	inodeSize       = 256
	inodesPerBlock  = BlockSize / inodeSize
	firstIno        = 11
	rootIno         = 2
	maxExtentLen    = 32768 // longer runs would read as "unwritten" extents
	extentsInInode  = 4
	extentsPerBlock = (BlockSize - 12) / 12
	maxLinks        = 65000
	extentMagic     = 0xf30a

	compatSparseSuper2 = 0x200
	incompatFiletype   = 0x2
	incompatExtents    = 0x40
	incompatFlexBG     = 0x200
	roSparseSuper      = 0x1
	roLargeFile        = 0x2
	roDirNlink         = 0x20
	roExtraIsize       = 0x40
	roReadonly         = 0x1000
	roSharedBlocks     = 0x4000
	inodeFlagExtents   = 0x80000
	ftRegular, ftDir   = 1, 2
	modeDir, modeFile  = 0o040755, 0o100644
	extraIsize         = 32
	maxInodesPerGroup  = 8 * BlockSize
	maxBlocks          = 1 << 32 // 32-bit block numbers (16 TiB)
)

// Extent is a run of file data: Count blocks at file block Logical, stored at block Phys of the
// foreign device.
type Extent struct{ Logical, Count, Phys int64 }

// Node is a directory or a regular file. Files with the same non-zero Link are hard links to one inode.
type Node struct {
	Name     string
	Dir      bool
	Link     uint64
	Size     int64
	Mtime    int64 // nanoseconds since the Unix epoch
	Atime    int64
	Ctime    int64
	Crtime   int64
	Extents  []Extent
	Children []*Node
}

// Layout describes the device the kernel must be given.
type Layout struct {
	MetaBlocks  int64 // blocks served from the image; the foreign device starts here
	DataBlocks  int64
	TotalBlocks int64
	Groups      int
	Inodes      int // inodes in use
}

type ext struct{ lblk, count, pblk int64 }

type ino struct {
	num      uint32
	node     *Node
	parent   uint32
	links    int
	subdirs  int
	dirBlks  int64 // directories: blocks of entries
	exts     []ext // files: device blocks; directories: filled in once laid out
	treeBlks int64
	first    int64 // first block of this inode's own metadata (directory blocks, then tree blocks)
	mapped   int64
}

// Image is a planned file system, ready to be written.
type Image struct {
	lay              Layout
	inodes           []*ino // in inode-number order, the root first
	ipg, itb, gdt    int64
	bbStart, ibStart int64
	itStart, dStart  int64
	uuid             [16]byte
	label            string
	now              uint32
	highest          int64            // highest inode number in use
	numOf            map[*Node]uint32 // inode number of every node (hard links share one)
}

// Options name the file system.
type Options struct {
	UUID  [16]byte
	Label string
	Now   time.Time
}

// Plan lays out a file system for the tree under root on a foreign device of dataBlocks blocks.
func Plan(root *Node, dataBlocks int64, opt Options) (*Image, error) {
	if root == nil || !root.Dir {
		return nil, fmt.Errorf("shadowext4: the root must be a directory")
	}
	if dataBlocks <= 0 {
		return nil, fmt.Errorf("shadowext4: empty foreign device")
	}
	im := &Image{uuid: opt.UUID, label: opt.Label, now: uint32(opt.Now.Unix()), numOf: map[*Node]uint32{}}
	if opt.Now.IsZero() {
		im.now = uint32(time.Now().Unix())
	}
	byLink := map[uint64]*ino{}
	next := uint32(firstIno)
	var add func(n *Node, parent *ino) (*ino, error)
	add = func(n *Node, parent *ino) (*ino, error) {
		if parent != nil {
			if l := len(n.Name); l == 0 || l > 255 {
				return nil, fmt.Errorf("shadowext4: name of %d bytes", l)
			}
			if !n.Dir && n.Link != 0 {
				if in, ok := byLink[n.Link]; ok {
					if in.links++; in.links > maxLinks {
						return nil, fmt.Errorf("shadowext4: more than %d links to one file", maxLinks)
					}
					im.numOf[n] = in.num
					return in, nil
				}
			}
		}
		in := &ino{node: n, links: 1}
		if parent == nil {
			in.num, in.parent, in.links = rootIno, rootIno, 2
		} else {
			in.num, in.parent = next, parent.num
			next++
			if next == 0 {
				return nil, fmt.Errorf("shadowext4: too many inodes")
			}
		}
		im.inodes = append(im.inodes, in)
		im.numOf[n] = in.num
		if !n.Dir {
			if n.Link != 0 {
				byLink[n.Link] = in
			}
			return in, in.planFile(dataBlocks)
		}
		in.links = 2
		used := int64(24) // "." and ".."
		in.dirBlks = 1
		for _, c := range n.Children {
			if _, err := add(c, in); err != nil {
				return nil, err
			}
			if c.Dir {
				in.subdirs++
			}
			sz := direntLen(len(c.Name))
			if used+sz > BlockSize {
				in.dirBlks++
				used = 0
			}
			used += sz
		}
		if in.dirBlks > extentsInInode*maxExtentLen {
			return nil, fmt.Errorf("shadowext4: directory %q is too large", n.Name)
		}
		return in, nil
	}
	if _, err := add(root, nil); err != nil {
		return nil, err
	}
	highest := int64(next - 1)
	im.highest = highest
	var own int64
	for _, in := range im.inodes {
		own += in.dirBlks + in.treeBlks
	}
	// The number of groups depends on the size of the front region and the other way round.
	meta := int64(0)
	for {
		total := meta + dataBlocks
		if total >= maxBlocks {
			return nil, fmt.Errorf("shadowext4: device of %d blocks is too large", total)
		}
		groups := (total + blocksPerGroup - 1) / blocksPerGroup
		ipg := (highest + groups - 1) / groups
		ipg = (ipg + inodesPerBlock - 1) / inodesPerBlock * inodesPerBlock
		if ipg > maxInodesPerGroup {
			return nil, fmt.Errorf("shadowext4: %d inodes do not fit %d block groups", highest, groups)
		}
		if groups*ipg >= 1<<32 {
			return nil, fmt.Errorf("shadowext4: total inode count %d overflows 32-bit superblock field", groups*ipg)
		}
		im.ipg, im.itb, im.gdt = ipg, ipg/inodesPerBlock, (groups*32+BlockSize-1)/BlockSize
		im.bbStart = 1 + im.gdt
		im.ibStart = im.bbStart + groups
		im.itStart = im.ibStart + groups
		im.dStart = im.itStart + groups*im.itb
		need := im.dStart + own
		im.lay = Layout{MetaBlocks: need, DataBlocks: dataBlocks, TotalBlocks: need + dataBlocks, Groups: int(groups), Inodes: len(im.inodes)}
		if need == meta {
			break
		}
		meta = need
	}
	at := im.dStart
	for _, in := range im.inodes {
		in.first = at
		at += in.dirBlks + in.treeBlks
		if in.node.Dir {
			for done := int64(0); done < in.dirBlks; done += maxExtentLen {
				n := in.dirBlks - done
				if n > maxExtentLen {
					n = maxExtentLen
				}
				in.exts = append(in.exts, ext{done, n, in.first + done})
			}
			in.mapped = in.dirBlks
			continue
		}
		for i := range in.exts { // foreign blocks become device blocks
			in.exts[i].pblk += im.lay.MetaBlocks
		}
	}
	return im, nil
}

// Layout returns the device geometry.
func (im *Image) Layout() Layout { return im.lay }

func direntLen(name int) int64 { return int64(8+name+3) &^ 3 }

// planFile validates a file's extents and turns them into ext4 extents (still in foreign blocks).
func (in *ino) planFile(dataBlocks int64) error {
	n := in.node
	if n.Size < 0 {
		return fmt.Errorf("shadowext4: %q: negative size", n.Name)
	}
	fileBlocks := (n.Size + BlockSize - 1) / BlockSize
	if fileBlocks >= 1<<32 {
		return fmt.Errorf("shadowext4: %q is too large", n.Name)
	}
	end := int64(0)
	for _, e := range n.Extents {
		if e.Count <= 0 || e.Logical < end || e.Logical > fileBlocks-e.Count {
			return fmt.Errorf("shadowext4: %q: extent %d+%d outside the file or out of order", n.Name, e.Logical, e.Count)
		}
		if e.Phys < 0 || e.Phys > dataBlocks-e.Count {
			return fmt.Errorf("shadowext4: %q: extent at block %d outside the foreign device", n.Name, e.Phys)
		}
		end = e.Logical + e.Count
		in.mapped += e.Count
		l, c, p := e.Logical, e.Count, e.Phys
		if k := len(in.exts) - 1; k >= 0 && in.exts[k].lblk+in.exts[k].count == l && in.exts[k].pblk+in.exts[k].count == p {
			l, p, c = in.exts[k].lblk, in.exts[k].pblk, c+in.exts[k].count // one run split by APFS
			in.exts = in.exts[:k]
		}
		for c > 0 {
			run := c
			if run > maxExtentLen {
				run = maxExtentLen
			}
			in.exts = append(in.exts, ext{l, run, p})
			l, p, c = l+run, p+run, c-run
		}
	}
	if n := int64(len(in.exts)); n > extentsInInode {
		leaves := (n + extentsPerBlock - 1) / extentsPerBlock
		in.treeBlks = leaves
		if leaves > extentsInInode {
			idx := (leaves + extentsPerBlock - 1) / extentsPerBlock
			if idx > extentsInInode {
				return fmt.Errorf("shadowext4: %q has too many extents (%d)", in.node.Name, n)
			}
			in.treeBlks += idx
		}
	}
	return nil
}

func le16(b []byte, o int, v uint16) { binary.LittleEndian.PutUint16(b[o:], v) }
func le32(b []byte, o int, v uint32) { binary.LittleEndian.PutUint32(b[o:], v) }

// seqWriter writes blocks in increasing order and leaves all-zero blocks out (the image is sparse).
type seqWriter struct {
	w     io.WriterAt
	buf   []byte
	start int64
	next  int64
	err   error
	bytes int64
}

func (s *seqWriter) flush() {
	if len(s.buf) > 0 && s.err == nil {
		_, s.err = s.w.WriteAt(s.buf, s.start*BlockSize)
		s.bytes += int64(len(s.buf))
	}
	s.buf = s.buf[:0]
}

func (s *seqWriter) put(block int64, data []byte) {
	if block < s.next {
		panic("shadowext4: blocks written out of order")
	}
	s.next = block + 1
	zero := true
	for _, c := range data {
		if c != 0 {
			zero = false
			break
		}
	}
	if zero {
		return
	}
	if len(s.buf) > 0 && (s.start+int64(len(s.buf)/BlockSize) != block || len(s.buf) >= 1<<20) {
		s.flush()
	}
	if len(s.buf) == 0 {
		s.start = block
	}
	s.buf = append(s.buf, data...)
}

// WriteTo writes the image: MetaBlocks blocks, of which only the non-zero ones are written. It
// returns the number of bytes written.
func (im *Image) WriteTo(w io.WriterAt) (int64, error) {
	lay := im.lay
	groups := int64(lay.Groups)
	sw := &seqWriter{w: w}

	// Used blocks: the whole front region and every file extent (clones may share blocks).
	type run struct{ a, b int64 }
	runs := []run{{0, lay.MetaBlocks}}
	for _, in := range im.inodes {
		if !in.node.Dir {
			for _, e := range in.exts {
				runs = append(runs, run{e.pblk, e.pblk + e.count})
			}
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].a < runs[j].a })
	merged := runs[:0]
	for _, r := range runs {
		if k := len(merged) - 1; k >= 0 && r.a <= merged[k].b {
			if r.b > merged[k].b {
				merged[k].b = r.b
			}
			continue
		}
		merged = append(merged, r)
	}
	freeBlocks := make([]uint16, groups)
	usedInodes := make([]int64, groups)
	usedDirs := make([]uint16, groups)
	for _, in := range im.inodes {
		g := (int64(in.num) - 1) / im.ipg
		if in.node.Dir {
			usedDirs[g]++
		}
	}
	highest := im.highest
	for g := int64(0); g < groups; g++ { // inode numbers are handed out without gaps
		lo, hi := g*im.ipg+1, (g+1)*im.ipg
		if highest >= lo {
			usedInodes[g] = min64(highest, hi) - lo + 1
		}
	}

	// Block bitmaps are generated first because the descriptors need their free counts.
	bm := make([]byte, BlockSize)
	bitmaps := func(emit func(g int64, bm []byte)) {
		k := 0
		for g := int64(0); g < groups; g++ {
			clear(bm)
			lo, hi := g*blocksPerGroup, (g+1)*blocksPerGroup
			end := min64(hi, lay.TotalBlocks)
			used := int64(0)
			for k < len(merged) && merged[k].b <= lo {
				k++
			}
			for j := k; j < len(merged) && merged[j].a < end; j++ {
				a, b := max64(merged[j].a, lo), min64(merged[j].b, end)
				setBits(bm, a-lo, b-lo)
				used += b - a
			}
			freeBlocks[g] = uint16(end - lo - used)
			setBits(bm, end-lo, blocksPerGroup) // padding past the end of the last group
			emit(g, bm)
		}
	}
	bitmaps(func(int64, []byte) {})
	var freeTotal, freeInodes int64
	for g := int64(0); g < groups; g++ {
		freeTotal += int64(freeBlocks[g])
		freeInodes += im.ipg - usedInodes[g]
	}

	sb := make([]byte, BlockSize)
	s := sb[1024:]
	le32(s, 0, uint32(groups*im.ipg))
	le32(s, 4, uint32(lay.TotalBlocks))
	le32(s, 12, uint32(freeTotal))
	le32(s, 16, uint32(freeInodes))
	le32(s, 24, 2) // 4 KiB blocks
	le32(s, 28, 2)
	le32(s, 32, blocksPerGroup)
	le32(s, 36, blocksPerGroup)
	le32(s, 40, uint32(im.ipg))
	le32(s, 48, im.now)
	le16(s, 54, 0xffff)
	le16(s, 56, 0xef53)
	le16(s, 58, 1) // clean
	le16(s, 60, 2) // on error: remount read-only
	le32(s, 64, im.now)
	le32(s, 76, 1) // dynamic revision
	le32(s, 84, firstIno)
	le16(s, 88, inodeSize)
	le32(s, 92, compatSparseSuper2)
	le32(s, 96, incompatFiletype|incompatExtents|incompatFlexBG)
	le32(s, 100, roSparseSuper|roLargeFile|roDirNlink|roExtraIsize|roReadonly|roSharedBlocks)
	copy(s[104:120], im.uuid[:])
	copy(s[120:136], im.label)
	le32(s, 264, im.now)
	le16(s, 348, extraIsize)
	le16(s, 350, extraIsize)
	flex := byte(4)
	for flex < 31 && int64(1)<<flex < groups {
		flex++
	}
	s[372] = flex
	sw.put(0, sb)

	gd := make([]byte, im.gdt*BlockSize)
	for g := int64(0); g < groups; g++ {
		d := gd[g*32:]
		le32(d, 0, uint32(im.bbStart+g))
		le32(d, 4, uint32(im.ibStart+g))
		le32(d, 8, uint32(im.itStart+g*im.itb))
		le16(d, 12, freeBlocks[g])
		le16(d, 14, uint16(im.ipg-usedInodes[g]))
		le16(d, 16, usedDirs[g])
	}
	for i := int64(0); i < im.gdt; i++ {
		sw.put(1+i, gd[i*BlockSize:(i+1)*BlockSize])
	}
	bitmaps(func(g int64, bm []byte) { sw.put(im.bbStart+g, bm) })
	for g := int64(0); g < groups; g++ {
		clear(bm)
		setBits(bm, 0, usedInodes[g])
		setBits(bm, im.ipg, 8*BlockSize)
		sw.put(im.ibStart+g, bm)
	}

	// Inode tables, one block at a time; im.inodes is in inode-number order after the root.
	table := map[uint32]*ino{}
	for _, in := range im.inodes {
		table[in.num] = in
	}
	blk := make([]byte, BlockSize)
	for b := int64(0); b < groups*im.itb; b++ {
		for i := range blk {
			blk[i] = 0
		}
		any := false
		for i := int64(0); i < inodesPerBlock; i++ {
			if in := table[uint32(b*inodesPerBlock+i+1)]; in != nil {
				im.putInode(blk[i*inodeSize:(i+1)*inodeSize], in)
				any = true
			}
		}
		if any {
			sw.put(im.itStart+b, blk)
		}
	}
	// Directory and extent-tree blocks, in the order they were laid out.
	for _, in := range im.inodes {
		if in.node.Dir {
			im.putDir(sw, in)
			continue
		}
		im.putTree(sw, in)
	}
	sw.flush()
	return sw.bytes, sw.err
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func setBits(bm []byte, from, to int64) {
	for from < to && from&7 != 0 {
		bm[from>>3] |= 1 << (from & 7)
		from++
	}
	for ; from+8 <= to; from += 8 {
		bm[from>>3] = 0xff
	}
	for ; from < to; from++ {
		bm[from>>3] |= 1 << (from & 7)
	}
}

// timeFields splits nanoseconds into ext4's 32-bit seconds and the extra field (nanoseconds and
// the two epoch bits that carry the seconds past 2038).
func timeFields(ns int64) (sec uint32, extra uint32) {
	if ns < 0 {
		ns = 0
	}
	s, n := ns/1e9, ns%1e9
	if s >= 1<<34 {
		s, n = 1<<34-1, 0
	}
	epoch := uint32((s - int64(int32(uint32(s)))) >> 32 & 3)
	return uint32(s), uint32(n)<<2 | epoch
}

func (im *Image) putInode(b []byte, in *ino) {
	n := in.node
	mode, size, links := uint16(modeFile), n.Size, in.links
	if n.Dir {
		mode, size, links = modeDir, in.dirBlks*BlockSize, 2+in.subdirs
		if links > maxLinks {
			links = 1 // dir_nlink: the count is not kept
		}
	}
	le16(b, 0, mode)
	le32(b, 4, uint32(size))
	le32(b, 108, uint32(size>>32))
	at, ax := timeFields(n.Atime)
	ct, cx := timeFields(n.Ctime)
	mt, mx := timeFields(n.Mtime)
	cr, crx := timeFields(n.Crtime)
	le32(b, 8, at)
	le32(b, 12, ct)
	le32(b, 16, mt)
	le16(b, 26, uint16(links))
	sectors := (in.mapped + in.treeBlks) * (BlockSize / 512)
	le32(b, 28, uint32(sectors))
	le16(b, 116, uint16(sectors>>32))
	le32(b, 32, inodeFlagExtents)
	le16(b, 128, extraIsize)
	le32(b, 132, cx)
	le32(b, 136, mx)
	le32(b, 140, ax)
	le32(b, 144, cr)
	le32(b, 148, crx)
	im.putExtentRoot(b[40:100], in)
}

func extentHeader(b []byte, entries, max, depth int) {
	le16(b, 0, extentMagic)
	le16(b, 2, uint16(entries))
	le16(b, 4, uint16(max))
	le16(b, 6, uint16(depth))
}

func putLeaf(b []byte, e ext) {
	le32(b, 0, uint32(e.lblk))
	le16(b, 4, uint16(e.count))
	le16(b, 6, uint16(e.pblk>>32))
	le32(b, 8, uint32(e.pblk))
}

func putIndex(b []byte, lblk, child int64) {
	le32(b, 0, uint32(lblk))
	le32(b, 4, uint32(child))
	le16(b, 8, uint16(child>>32))
}

// treeShape returns, for a file with a tree, the number of leaf blocks and of index blocks. The leaf
// blocks come first on disk, then the index blocks.
func (in *ino) treeShape() (leaves, idx int64) {
	n := int64(len(in.exts))
	if n <= extentsInInode {
		return 0, 0
	}
	leaves = (n + extentsPerBlock - 1) / extentsPerBlock
	if leaves > extentsInInode {
		idx = (leaves + extentsPerBlock - 1) / extentsPerBlock
	}
	return
}

func (im *Image) putExtentRoot(b []byte, in *ino) {
	leaves, idx := in.treeShape()
	base := in.first + in.dirBlks
	switch {
	case leaves == 0:
		extentHeader(b, len(in.exts), extentsInInode, 0)
		for i, e := range in.exts {
			putLeaf(b[12+12*i:], e)
		}
	case idx == 0:
		extentHeader(b, int(leaves), extentsInInode, 1)
		for i := int64(0); i < leaves; i++ {
			putIndex(b[12+12*i:], in.exts[i*extentsPerBlock].lblk, base+i)
		}
	default:
		extentHeader(b, int(idx), extentsInInode, 2)
		for i := int64(0); i < idx; i++ {
			putIndex(b[12+12*i:], in.exts[i*extentsPerBlock*extentsPerBlock].lblk, base+leaves+i)
		}
	}
}

func (im *Image) putTree(sw *seqWriter, in *ino) {
	leaves, idx := in.treeShape()
	base := in.first + in.dirBlks
	for i := int64(0); i < leaves; i++ {
		b := make([]byte, BlockSize)
		part := in.exts[i*extentsPerBlock : min64(int64(len(in.exts)), (i+1)*extentsPerBlock)]
		extentHeader(b, len(part), extentsPerBlock, 0)
		for j, e := range part {
			putLeaf(b[12+12*j:], e)
		}
		sw.put(base+i, b)
	}
	for i := int64(0); i < idx; i++ {
		b := make([]byte, BlockSize)
		first, last := i*extentsPerBlock, min64(leaves, (i+1)*extentsPerBlock)
		extentHeader(b, int(last-first), extentsPerBlock, 1)
		for j := first; j < last; j++ {
			putIndex(b[12+12*(j-first):], in.exts[j*extentsPerBlock].lblk, base+j)
		}
		sw.put(base+leaves+i, b)
	}
}

func (im *Image) putDir(sw *seqWriter, in *ino) {
	type dirent struct {
		ino  uint32
		ft   byte
		name string
	}
	ents := []dirent{{in.num, ftDir, "."}, {in.parent, ftDir, ".."}}
	for _, c := range in.node.Children {
		ft := byte(ftRegular)
		if c.Dir {
			ft = ftDir
		}
		ents = append(ents, dirent{im.numOf[c], ft, c.Name})
	}
	b := make([]byte, BlockSize)
	used, last, blk := 0, -1, int64(0)
	flushBlock := func() {
		le16(b, last+4, uint16(BlockSize-last)) // the last entry owns the rest of the block
		sw.put(in.first+blk, b)
		b = make([]byte, BlockSize)
		used, last = 0, -1
		blk++
	}
	for _, e := range ents {
		sz := int(direntLen(len(e.name)))
		if used+sz > BlockSize {
			flushBlock()
		}
		le32(b, used, e.ino)
		le16(b, used+4, uint16(sz))
		b[used+6], b[used+7] = byte(len(e.name)), e.ft
		copy(b[used+8:], e.name)
		last, used = used, used+sz
	}
	flushBlock()
}
