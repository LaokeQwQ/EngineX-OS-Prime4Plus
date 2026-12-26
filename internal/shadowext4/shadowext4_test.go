package shadowext4

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// blockData is the content of foreign block n in the tests: its own number, repeated.
func blockData(n int64) []byte {
	b := make([]byte, BlockSize)
	for i := 0; i < BlockSize; i += 8 {
		binary.LittleEndian.PutUint64(b[i:], uint64(n)^0xa5a5a5a5a5a5a5a5)
	}
	return b
}

type built struct {
	path  string
	lay   Layout
	files map[string]*Node // by path
}

// build writes [image][foreign device] into one file, the way dm-linear presents them.
func build(t *testing.T, root *Node, dataBlocks int64) built {
	t.Helper()
	im, err := Plan(root, dataBlocks, Options{Label: "SHADOWTEST", Now: time.Unix(1_780_000_000, 0)})
	if err != nil {
		t.Fatal(err)
	}
	lay := im.Layout()
	path := filepath.Join(t.TempDir(), "dev.img")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(lay.TotalBlocks * BlockSize); err != nil {
		t.Fatal(err)
	}
	n, err := im.WriteTo(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("layout %+v, %d KiB written", lay, n>>10)
	out := built{path: path, lay: lay, files: map[string]*Node{}}
	var walk func(prefix string, d *Node)
	walk = func(prefix string, d *Node) {
		for _, c := range d.Children {
			out.files[prefix+c.Name] = c
			if c.Dir {
				walk(prefix+c.Name+"/", c)
				continue
			}
			for _, e := range c.Extents {
				for i := int64(0); i < e.Count; i++ {
					if _, err := f.WriteAt(blockData(e.Phys+i), (lay.MetaBlocks+e.Phys+i)*BlockSize); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	walk("", root)
	return out
}

func want(n *Node) []byte {
	buf := make([]byte, (n.Size+BlockSize-1)/BlockSize*BlockSize)
	for _, e := range n.Extents {
		for i := int64(0); i < e.Count; i++ {
			copy(buf[(e.Logical+i)*BlockSize:], blockData(e.Phys+i))
		}
	}
	return buf[:n.Size]
}

func file(name string, size int64, exts ...Extent) *Node {
	return &Node{Name: name, Size: size, Extents: exts, Mtime: 1_700_000_000_123_456_789, Atime: 1_700_000_001_000_000_000, Ctime: 1_700_000_002_000_000_000, Crtime: 1_600_000_000_000_000_000}
}

func dir(name string, children ...*Node) *Node {
	return &Node{Name: name, Dir: true, Children: children, Mtime: 1_650_000_000_000_000_500}
}

func sampleTree() *Node {
	var frag5, frag2000 []Extent
	for i := int64(0); i < 5; i++ {
		frag5 = append(frag5, Extent{i * 2, 2, 1000 + i*10})
	}
	for i := int64(0); i < 2000; i++ { // more than 4*340 extents: a two-level tree
		frag2000 = append(frag2000, Extent{i, 1, 90000 - i*3})
	}
	var many []*Node
	for i := 0; i < 1500; i++ {
		many = append(many, file(fmt.Sprintf("entry-%04d-%s.txt", i, strings.Repeat("x", i%40)), 10, Extent{0, 1, 50000 + int64(i)}))
	}
	hard := file("original.wav", 3*BlockSize+17, Extent{0, 4, 2000})
	hard.Link = 77
	link := *hard
	link.Name = "second-name.wav"
	big := file("contiguous-300MiB.wav", 76800*BlockSize, Extent{0, 76800, 10000}) // split into 32768-block extents
	return dir("",
		dir("Empty Dir"),
		file("Empty File.txt", 0),
		dir("Many", many...),
		dir("Music",
			file("one-extent.wav", 5*BlockSize-100, Extent{0, 5, 100}),
			file("five-extents.wav", 10*BlockSize, frag5...),
			file("two-thousand-extents.wav", 2000*BlockSize-1, frag2000...),
			file("sparse.bin", 1000*BlockSize, Extent{0, 2, 3000}, Extent{998, 2, 3010}),
			file("clone-a.wav", 4*BlockSize, Extent{0, 4, 4000}),
			file("clone-b.wav", 4*BlockSize, Extent{0, 4, 4000}),
			hard, big,
			dir("Sets", dir("2026", dir("Deep", &link))),
		),
		dir("Музыка", file("трек №1.wav", 100, Extent{0, 1, 5000}), file(strings.Repeat("L", 255), 1, Extent{0, 1, 5001})),
	)
}

func tool(t *testing.T, name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		for _, d := range []string{"/sbin", "/usr/sbin", "/opt/homebrew/opt/e2fsprogs/sbin", "/usr/local/opt/e2fsprogs/sbin"} {
			if _, err := os.Stat(filepath.Join(d, name)); err == nil {
				return filepath.Join(d, name)
			}
		}
		t.Skipf("%s is not installed", name)
	}
	return p
}

// e2fsck must find nothing wrong except the missing lost+found, which a read-only view does not carry.
func fsck(t *testing.T, path string) {
	t.Helper()
	out, _ := exec.Command(tool(t, "e2fsck"), "-fn", path).CombinedOutput()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case strings.HasPrefix(line, "e2fsck "), strings.HasPrefix(line, "Pass "), line == "",
			strings.HasPrefix(line, "/lost+found not found"), strings.Contains(line, "WARNING: Filesystem still has errors"),
			strings.Contains(line, "files (") && strings.Contains(line, "blocks"):
		default:
			t.Errorf("e2fsck: %s", line)
		}
	}
	if t.Failed() {
		t.Logf("full e2fsck output:\n%s", out)
	}
}

func TestImagePassesFsckAndReadsBack(t *testing.T) {
	b := build(t, sampleTree(), 100_000) // three full block groups and a short one
	if b.lay.Groups != 4 {
		t.Errorf("groups = %d", b.lay.Groups)
	}
	fsck(t, b.path)
	debugfs := tool(t, "debugfs")
	for p, n := range b.files {
		if n.Dir {
			continue
		}
		got, err := exec.Command(debugfs, "-R", "cat \"/"+p+"\"", b.path).Output()
		if err != nil || !bytes.Equal(got, want(n)) {
			t.Errorf("%q: %d bytes read back (%v), want %d", p, len(got), err, n.Size)
		}
	}
	stat, _ := exec.Command(debugfs, "-R", "stat /Music/original.wav", b.path).Output()
	for _, needle := range []string{"Links: 2", "Mode:  0644", "mtime: 0x6553f100:1d6f3454", "crtime: 0x5f5e1000"} {
		if !strings.Contains(string(stat), needle) {
			t.Errorf("stat of the hard-linked file lacks %q:\n%s", needle, stat)
		}
	}
}

func TestLayoutKeepsMetadataInFront(t *testing.T) {
	b := build(t, sampleTree(), 100_000)
	out, _ := exec.Command(tool(t, "dumpe2fs"), b.path).CombinedOutput()
	s := string(out)
	for _, needle := range []string{"read-only", "shared_blocks", "flex_bg", "sparse_super2", "extent"} {
		if !strings.Contains(s, needle) {
			t.Errorf("dumpe2fs does not list %q", needle)
		}
	}
	if strings.Contains(s, "has_journal") || strings.Contains(s, "Backup superblock") {
		t.Errorf("the image has a journal or a backup superblock")
	}
	var high int64
	for _, line := range strings.Split(s, "\n") {
		for _, key := range []string{"bitmap at ", "table at "} {
			for rest := line; strings.Contains(rest, key); {
				rest = rest[strings.Index(rest, key)+len(key):]
				var a, z int64
				if n, _ := fmt.Sscanf(rest, "%d-%d", &a, &z); n == 2 && z > high {
					high = z
				} else if n >= 1 && a > high {
					high = a
				}
			}
		}
	}
	if high == 0 || high >= b.lay.MetaBlocks {
		t.Errorf("group metadata reaches block %d, the front region ends at %d", high, b.lay.MetaBlocks)
	}
}

func TestPlanRejectsBadExtents(t *testing.T) {
	for name, n := range map[string]*Node{
		"past the foreign device": file("a", BlockSize, Extent{0, 1, 100}),
		"negative block":          file("a", BlockSize, Extent{0, 1, -1}),
		"past the end of file":    file("a", BlockSize, Extent{0, 2, 1}),
		"overlapping":             file("a", 4*BlockSize, Extent{0, 2, 1}, Extent{1, 2, 10}),
		"out of order":            file("a", 4*BlockSize, Extent{2, 1, 1}, Extent{0, 1, 10}),
		"empty extent":            file("a", 4*BlockSize, Extent{0, 0, 1}),
		"overflowing count":       file("a", 4*BlockSize, Extent{0, 1 << 62, 1}),
		"empty name":              file("", 0),
		"long name":               file(strings.Repeat("n", 256), 0),
	} {
		if _, err := Plan(dir("", n), 100, Options{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Plan(file("x", 0), 100, Options{}); err == nil {
		t.Errorf("a file as the root: accepted")
	}
}

func TestSmallAndLargeGeometry(t *testing.T) {
	// An empty volume on a device smaller than one block group.
	b := build(t, dir(""), 2000)
	fsck(t, b.path)
	// 70 000 empty files on a small device need more inodes than its block groups can hold.
	var many []*Node
	for i := 0; i < 70_000; i++ {
		many = append(many, file(fmt.Sprintf("f%05d", i), 0))
	}
	if _, err := Plan(dir("", many...), 2000, Options{}); err == nil || !strings.Contains(err.Error(), "do not fit") {
		t.Errorf("70 000 inodes on a one-group device: %v", err)
	}
	// A 1 TiB device: the front region stays small and the plan is quick.
	im, err := Plan(sampleTree(), 1<<28, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if lay := im.Layout(); lay.Groups != 8194 && lay.Groups != 8193 || lay.MetaBlocks > 60_000 {
		t.Errorf("1 TiB layout: %+v", lay)
	}
	// A 2 TiB device (512 Mi blocks): metadata stays bounded (< 256 MiB) and writes cleanly.
	var twoTB []*Node
	for i := 0; i < 10_000; i++ {
		twoTB = append(twoTB, file(fmt.Sprintf("track-%05d.flac", i), 4*BlockSize, Extent{0, 4, int64(100 + i*8)}))
	}
	im2, err := Plan(dir("", twoTB...), 1<<29, Options{Label: "TWO_TB"})
	if err != nil {
		t.Fatalf("2 TiB plan: %v", err)
	}
	lay2 := im2.Layout()
	if lay2.Groups < 16384 || lay2.Groups > 16390 {
		t.Errorf("2 TiB groups: %d", lay2.Groups)
	}
	if metaMiB := (lay2.MetaBlocks * BlockSize) >> 20; metaMiB > 256 {
		t.Errorf("2 TiB metadata too large: %d MiB (%+v)", metaMiB, lay2)
	}
	var sink discardAt
	written, err := im2.WriteTo(&sink)
	if err != nil {
		t.Fatalf("2 TiB WriteTo: %v", err)
	}
	if written <= 0 || written > lay2.MetaBlocks*BlockSize {
		t.Errorf("2 TiB written bytes out of bounds: %d (meta %d)", written, lay2.MetaBlocks*BlockSize)
	}
	// Exactly maxBlocks (1<<32) would wrap 32-bit s_blocks_count to 0 and must be refused.
	if _, err := Plan(dir(""), maxBlocks, Options{}); err == nil {
		t.Errorf("total == 1<<32: accepted, would wrap uint32 s_blocks_count")
	}
	if _, err := Plan(dir("", file("huge", maxBlocks*BlockSize)), 1000, Options{}); err == nil {
		t.Errorf("fileBlocks == 1<<32: accepted, would overflow 32-bit ee_block")
	}
}

type discardAt struct{}

func (*discardAt) WriteAt(p []byte, _ int64) (int, error) { return len(p), nil }
