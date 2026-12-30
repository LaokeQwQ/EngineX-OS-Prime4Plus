package apfsro

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/apfsro/apfstest"
)

func sample() []apfstest.Entry {
	es := []apfstest.Entry{
		{Path: "Music/track.wav", Size: 5*apfstest.BS - 100, Mtime: 1_700_000_000_123_456_789},
		{Path: "Music/fragmented.wav", Size: 40 * apfstest.BS, Frag: 9},
		{Path: "Music/sparse.bin", Size: 30 * apfstest.BS, Frag: 3, Hole: true},
		{Path: "Music/Sets/2026/Deep/bottom.wav", Size: 1},
		{Path: "Music/Sets/second-name.wav", LinkTo: "Music/track.wav"},
		{Path: "Музыка/трек №1.wav", Size: 4096},
		{Path: "Empty Dir", Dir: true, Mtime: 1_600_000_000_500_000_000},
		{Path: "Empty File.txt"},
		{Path: "Notes/compressed.txt", Size: 100, BSDFlags: 0x20},
		{Path: "Notes/encrypted.bin", Size: 8192, Crypto: true},
		{Path: "Notes/link", Mode: 0o120755},
		{Path: "Notes/fifo", Mode: 0o010644},
		{Path: "Notes/bad\xffname.txt", Size: 10},
	}
	for i := 0; i < 600; i++ { // enough records for a file-system tree and an object map with several levels
		es = append(es, apfstest.Entry{Path: fmt.Sprintf("Many/dir-%02d/file-%04d.txt", i%20, i), Size: int64(i%5) * 1000})
	}
	return es
}

func TestSyntheticTree(t *testing.T) {
	im := apfstest.New(sample())
	vol, err := Open(im, im.Size(), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if vol.XID != apfstest.XID || vol.Block0 != apfstest.XID-1 || vol.NXSBBlock != im.NXSB {
		t.Errorf("checkpoint %d at block %d (block 0 holds %d): want the newest, %d at block %d", vol.XID, vol.NXSBBlock, vol.Block0, apfstest.XID, im.NXSB)
	}
	want := Skipped{Decmpfs: 1, Encrypted: 1, Symlink: 1, Special: 1, BadName: 1}
	if vol.Skipped != want || vol.Files != 606 || vol.Dirs != 29 || vol.Name != "SYNTH" {
		t.Errorf("volume %q: %d files, %d dirs, skipped %+v", vol.Name, vol.Files, vol.Dirs, vol.Skipped)
	}
	got := map[string]*Entry{}
	vol.Walk(func(p string, e *Entry) { got[p] = e })
	for path := range im.Files {
		e := got[path]
		if strings.HasPrefix(path, "Notes/") {
			if e != nil {
				t.Errorf("%q is served", path)
			}
			continue
		}
		var buf bytes.Buffer
		if e == nil || vol.ReadFile(im, e, &buf) != nil || !bytes.Equal(buf.Bytes(), im.Content(path)) {
			t.Errorf("%q: wrong content", path)
		}
	}
	if a, b := got["Music/track.wav"], got["Music/Sets/second-name.wav"]; a == nil || b == nil || a.Ino != b.Ino || a.Mtime != 1_700_000_000_123_456_789 {
		t.Errorf("hard link or mtime lost: %+v %+v", a, b)
	}
	if e := got["Music/fragmented.wav"]; len(e.Extents) != 9 {
		t.Errorf("fragmented file has %d extents", len(e.Extents))
	}
	if e := got["Music/sparse.bin"]; len(e.Extents) != 2 || e.Extents[1].Logical != 20*BlockSize {
		t.Errorf("sparse file: %+v", e.Extents)
	}
	if e := got["Empty Dir"]; e == nil || !e.Dir || e.Mtime != 1_600_000_000_500_000_000 {
		t.Errorf("empty directory: %+v", e)
	}
}

func put64(b []byte, off int, v uint64) { binary.LittleEndian.PutUint64(b[off:], v) }
func put32(b []byte, off int, v uint32) { binary.LittleEndian.PutUint32(b[off:], v) }

// Every case damages or changes one thing in a valid container; the volume must not be served.
func TestRefusals(t *testing.T) {
	base := apfstest.New(sample())
	if _, err := Open(base, base.Size(), DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, needle string
		change       func(im *apfstest.Image)
	}{
		{"newest superblock corrupt", "fails its checksum", func(im *apfstest.Image) { im.Block(im.NXSB)[200] ^= 1 }},
		{"block 0 corrupt", "block 0", func(im *apfstest.Image) { im.Block(0)[200] ^= 1 }},
		{"container object map corrupt", "bad checksum", func(im *apfstest.Image) { im.Block(im.COmap)[60] ^= 1 }},
		{"volume superblock corrupt", "bad checksum", func(im *apfstest.Image) { im.Block(im.APSB)[60] ^= 1 }},
		{"volume object map corrupt", "bad checksum", func(im *apfstest.Image) { im.Block(im.VOmap)[60] ^= 1 }},
		{"file-system tree root corrupt", "bad checksum", func(im *apfstest.Image) { im.Block(im.FSRoot)[100] ^= 1 }},
		{"checkpoint map corrupt", "checkpoint map", func(im *apfstest.Image) { im.Block(im.CPM)[50] ^= 1 }},
		{"checkpoint map of another checkpoint", "checkpoint map", func(im *apfstest.Image) { put64(im.Block(im.CPM), 16, apfstest.XID-1); im.Seal(im.CPM) }},
		{"checkpoint map without its last flag", "last-map flag", func(im *apfstest.Image) { put32(im.Block(im.CPM), 32, 0); im.Seal(im.CPM) }},
		{"checkpoint map entry outside the data area", "outside the data area", func(im *apfstest.Image) { put64(im.Block(im.CPM), 72, 500); im.Seal(im.CPM) }},
		{"ephemeral object damaged", "ephemeral object", func(im *apfstest.Image) { im.Block(im.Ephemeral)[100] ^= 1 }},
		{"ephemeral object of another id", "ephemeral object", func(im *apfstest.Image) { put64(im.Block(im.Ephemeral), 8, 7); im.Seal(im.Ephemeral) }},
		{"superblock does not close its checkpoint", "does not close", func(im *apfstest.Image) { put32(im.Block(im.NXSB), 136, 4); im.Seal(im.NXSB) }},
		{"two volumes", "2 volumes", func(im *apfstest.Image) { put64(im.Block(im.NXSB), 192, 2000); im.Seal(im.NXSB) }},
		{"no volume", "0 volumes", func(im *apfstest.Image) { put64(im.Block(im.NXSB), 184, 0); im.Seal(im.NXSB) }},
		{"Fusion container", "incompatible features", func(im *apfstest.Image) { put64(im.Block(im.NXSB), 64, 0x102); im.Seal(im.NXSB) }},
		{"16 KiB blocks", "block size", func(im *apfstest.Image) { put32(im.Block(0), 36, 16384); im.Seal(0) }},
		{"container larger than the partition", "larger than its partition", func(im *apfstest.Image) { put64(im.Block(im.NXSB), 40, uint64(im.Blocks)+1); im.Seal(im.NXSB) }},
		{"encrypted volume", "is encrypted", func(im *apfstest.Image) { put64(im.Block(im.APSB), 264, 0); im.Seal(im.APSB) }},
		{"volume with a snapshot", "snapshots", func(im *apfstest.Image) { put64(im.Block(im.APSB), 216, 1); im.Seal(im.APSB) }},
		{"volume with a pending revert", "snapshots", func(im *apfstest.Image) { put64(im.Block(im.APSB), 160, 5); im.Seal(im.APSB) }},
		{"object map with snapshots", "has snapshots", func(im *apfstest.Image) { put32(im.Block(im.VOmap), 36, 1); im.Seal(im.VOmap) }},
		{"sealed volume", "incompatible features", func(im *apfstest.Image) { put64(im.Block(im.APSB), 56, 0x21); im.Seal(im.APSB) }},
		{"volume superblock newer than the checkpoint", "newer than the checkpoint", func(im *apfstest.Image) { put64(im.Block(im.APSB), 16, apfstest.XID+1); im.Seal(im.APSB) }},
		{"volume superblock with another id", "has id", func(im *apfstest.Image) { put64(im.Block(im.APSB), 8, 4242); im.Seal(im.APSB) }},
		{"tree root of another type", "has type", func(im *apfstest.Image) { put32(im.Block(im.FSRoot), 24, 0xb); im.Seal(im.FSRoot) }},
		{"tree root of another tree", "belongs to a tree", func(im *apfstest.Image) { put32(im.Block(im.FSRoot), 28, 0xb); im.Seal(im.FSRoot) }},
		{"tree node with a wild table of contents", "table of contents", func(im *apfstest.Image) { put32(im.Block(im.FSRoot), 36, 60000); im.Seal(im.FSRoot) }},
		{"tree node whose level contradicts its flags", "leaf flag", func(im *apfstest.Image) {
			b := im.Block(im.FSRoot)
			binary.LittleEndian.PutUint16(b[34:], 0)
			im.Seal(im.FSRoot)
		}},
	}
	for _, c := range cases {
		im := base.Clone()
		c.change(im)
		vol, err := Open(im, im.Size(), DefaultLimits())
		if !IsRefusal(err) || !strings.Contains(err.Error(), c.needle) {
			t.Errorf("%s: %v (volume %v), want a refusal with %q", c.name, err, vol != nil, c.needle)
		}
	}
}

// A file whose extents are wrong refuses the volume: the driver never guesses which blocks to serve.
func TestBadExtentsRefuseTheVolume(t *testing.T) {
	for name, tc := range map[string]struct {
		needle string
		change func(k, v []byte)
	}{
		"past the container":   {"runs past the container", func(k, v []byte) { put64(v, 8, 1<<40) }},
		"not block-aligned":    {"not block-aligned", func(k, v []byte) { put64(v, 0, 4097) }},
		"longer than the disk": {"longer than the container", func(k, v []byte) { put64(v, 0, 1<<50) }},
		"overlapping":          {"overlapping", func(k, v []byte) { put64(k, 8, 0) }},
		"absurd block":         {"out of range", func(k, v []byte) { put64(v, 8, 1<<63) }},
	} {
		im := apfstest.New([]apfstest.Entry{{Path: "a.wav", Size: 8 * apfstest.BS, Frag: 2}})
		// the second extent record of the only file, in the single leaf that is the tree root
		b := im.Block(im.FSRoot)
		toc, keys := 56, 56+int(binary.LittleEndian.Uint16(b[42:]))
		found := 0
		for i := 0; i < int(binary.LittleEndian.Uint32(b[36:])); i++ {
			e := b[toc+8*i:]
			k := b[keys+int(binary.LittleEndian.Uint16(e)):]
			if binary.LittleEndian.Uint64(k)>>60 != 8 {
				continue
			}
			if found++; found == 2 {
				vo := int(binary.LittleEndian.Uint16(e[4:]))
				tc.change(k, b[apfstest.BS-40-vo:])
			}
		}
		im.Seal(im.FSRoot)
		if _, err := Open(im, im.Size(), DefaultLimits()); found != 2 || !IsRefusal(err) || !strings.Contains(err.Error(), tc.needle) {
			t.Errorf("%s: %v, want a refusal with %q", name, err, tc.needle)
		}
	}
}

func TestSparseHoleLongerThanContainerAndShortDstream(t *testing.T) {
	const sparseSize = 64 << 30 // 64 GiB logical file on a tiny container
	patchSparse := func(realMiddle bool) *apfstest.Image {
		im := apfstest.New([]apfstest.Entry{
			{Path: "Music/song.wav", Size: 5*apfstest.BS - 100},
			{Path: "Disk/huge.dmg", Size: 12 * apfstest.BS, Frag: 3, Hole: true},
		})
		b := im.Block(im.FSRoot)
		toc, keys := 56, 56+int(binary.LittleEndian.Uint16(b[42:]))
		var hugeOID uint64
		for i := 0; i < int(binary.LittleEndian.Uint32(b[36:])); i++ {
			e := b[toc+8*i:]
			k := b[keys+int(binary.LittleEndian.Uint16(e)):]
			v := b[apfstest.BS-40-int(binary.LittleEndian.Uint16(e[4:])):]
			if binary.LittleEndian.Uint64(k)>>60 == 3 && binary.LittleEndian.Uint64(v[100:]) == 12*apfstest.BS {
				hugeOID = binary.LittleEndian.Uint64(k) & 0x0fffffffffffffff
				put64(v, 100, sparseSize)
			}
		}
		if hugeOID == 0 {
			t.Fatal("sparse inode not found")
		}
		extIdx := 0
		for i := 0; i < int(binary.LittleEndian.Uint32(b[36:])); i++ {
			e := b[toc+8*i:]
			k := b[keys+int(binary.LittleEndian.Uint16(e)):]
			v := b[apfstest.BS-40-int(binary.LittleEndian.Uint16(e[4:])):]
			hdr := binary.LittleEndian.Uint64(k)
			if hdr>>60 != 8 || hdr&0x0fffffffffffffff != hugeOID {
				continue
			}
			switch extIdx {
			case 1:
				put64(k, 8, 4*apfstest.BS)
				put64(v, 0, sparseSize-8*apfstest.BS)
				if realMiddle {
					put64(v, 8, 20)
				}
			case 2:
				put64(k, 8, sparseSize-4*apfstest.BS)
				put64(v, 0, 4*apfstest.BS)
			}
			extIdx++
		}
		im.Seal(im.FSRoot)
		return im
	}

	im := patchSparse(false)
	vol, err := Open(im, im.Size(), DefaultLimits())
	if err != nil {
		t.Fatalf("sparse hole longer than container refused drive: %v", err)
	}
	got := map[string]*Entry{}
	vol.Walk(func(p string, e *Entry) { got[p] = e })
	var songBuf bytes.Buffer
	if s := got["Music/song.wav"]; s == nil || vol.ReadFile(im, s, &songBuf) != nil || !bytes.Equal(songBuf.Bytes(), im.Content("Music/song.wav")) {
		t.Fatalf("normal song beside sparse file did not read cleanly: %+v", s)
	}
	if h := got["Disk/huge.dmg"]; h == nil || h.Size != sparseSize || len(h.Extents) != 2 || h.Extents[1].Logical != sparseSize-4*BlockSize {
		t.Fatalf("sparse file entry: %+v", h)
	}

	bad := patchSparse(true)
	if _, err := Open(bad, bad.Size(), DefaultLimits()); !IsRefusal(err) || !strings.Contains(err.Error(), "longer than the container") {
		t.Fatalf("real extent longer than container was not refused: %v", err)
	}

	// Alignment, overlap and int64 overflow checks still apply to holes.
	if _, err := planExtents([]rawExtent{{logical: 0, length: 4097, phys: 0}}, 8192, 64, "hole"); !IsRefusal(err) {
		t.Fatalf("unaligned hole accepted: %v", err)
	}
	if _, err := planExtents([]rawExtent{{logical: 0, length: 8192, phys: 0}, {logical: 4096, length: 4096, phys: 0}}, 16384, 64, "hole"); !IsRefusal(err) {
		t.Fatalf("overlapping hole accepted: %v", err)
	}
	if _, err := planExtents([]rawExtent{{logical: math.MaxInt64 - BlockSize + 1, length: 2 * BlockSize, phys: 0}}, 8192, 64, "hole"); !IsRefusal(err) {
		t.Fatalf("overflowing hole accepted: %v", err)
	}

	// dstreamSize: a size field shorter than 8 bytes, or ending behind the record, gives 0.
	mkInode := func(xsize uint16, totalLen int) []byte {
		v := make([]byte, 140)
		binary.LittleEndian.PutUint16(v[92:], 1)
		v[96] = inoExtDstream
		binary.LittleEndian.PutUint16(v[98:], xsize)
		put64(v, 100, 98765)
		return v[:totalLen]
	}
	if got := dstreamSize(mkInode(40, 140)); got != 98765 {
		t.Fatalf("valid dstreamSize = %d, want 98765", got)
	}
	if got := dstreamSize(mkInode(4, 140)); got != 0 {
		t.Fatalf("short xsize=4 dstreamSize = %d, want 0", got)
	}
	if got := dstreamSize(mkInode(40, 120)); got != 0 {
		t.Fatalf("truncated xsize=40 in 120-byte record dstreamSize = %d, want 0", got)
	}
}

func TestLimits(t *testing.T) {
	im := apfstest.New(sample())
	for name, lim := range map[string]Limits{
		"inodes":  {MaxInodes: 100, MaxExtents: 1 << 20, MaxNodes: 1 << 20, MaxDepth: 64},
		"extents": {MaxInodes: 1 << 20, MaxExtents: 100, MaxNodes: 1 << 20, MaxDepth: 64},
		"nodes":   {MaxInodes: 1 << 20, MaxExtents: 1 << 20, MaxNodes: 5, MaxDepth: 64},
		"depth":   {MaxInodes: 1 << 20, MaxExtents: 1 << 20, MaxNodes: 1 << 20, MaxDepth: 2},
	} {
		if _, err := Open(im, im.Size(), lim); !IsRefusal(err) {
			t.Errorf("limit on %s: %v", name, err)
		}
	}
}

func TestFletcherMatchesTheReference(t *testing.T) {
	im := apfstest.New(sample())
	for n := int64(0); n < int64(len(im.Meta)/apfstest.BS); n++ {
		if b := im.Block(n); binary.LittleEndian.Uint32(b[24:]) != 0 && !checksumOK(b) {
			t.Fatalf("block %d: checksum mismatch between the reader and the generator", n)
		}
	}
}

// FuzzOpen damages a small valid container and seals the damaged blocks again, so the damage gets
// past the checksums. Open must never panic, and whatever it serves must lie inside the container.
func FuzzOpen(f *testing.F) {
	base := apfstest.New([]apfstest.Entry{
		{Path: "Music/a.wav", Size: 10 * apfstest.BS, Frag: 3},
		{Path: "Music/Sets/b.wav", Size: 100},
		{Path: "Music/Sets/c.wav", LinkTo: "Music/a.wav"},
		{Path: "Empty", Dir: true},
	})
	f.Add([]byte{}, true)
	f.Add([]byte{0, 3, 40, 0xff}, true)
	f.Add([]byte{1, 0, 36, 7, 2, 1, 0, 9}, false)
	nblocks := int64(len(base.Meta) / apfstest.BS)
	f.Fuzz(func(t *testing.T, patch []byte, seal bool) {
		im := base.Clone()
		touched := map[int64]bool{}
		for i := 0; i+4 <= len(patch) && i < 400; i += 4 {
			blk := int64(patch[i]) % nblocks
			off := (int(patch[i+1])<<8 | int(patch[i+2])) % apfstest.BS
			im.Block(blk)[off] = patch[i+3]
			touched[blk] = true
		}
		if seal {
			for blk := range touched {
				im.Seal(blk)
			}
		}
		vol, err := Open(im, im.Size(), Limits{MaxInodes: 1000, MaxExtents: 1000, MaxNodes: 1000, MaxDepth: 16})
		if err != nil {
			return
		}
		vol.Walk(func(p string, e *Entry) {
			end := int64(0)
			for _, x := range e.Extents {
				if x.Phys <= 0 || x.Length <= 0 || x.Phys+x.Length/BlockSize > vol.Blocks || x.Logical < end || x.Logical >= e.Size {
					t.Fatalf("%q: extent %+v outside the container (%d blocks) or the file (%d bytes)", p, x, vol.Blocks, e.Size)
				}
				end = x.Logical + x.Length
			}
			if !nameOK(e.Name) {
				t.Fatalf("served a name ext4 cannot hold: %q", e.Name)
			}
		})
	})
}
