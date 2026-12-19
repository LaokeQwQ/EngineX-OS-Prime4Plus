package apfsro

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The macOS-made fixture (tools/apfs-shadow/make_macos_fixture.sh). APFS_SHADOW_FIXTURE names its
// directory; in the firmware lab it is <ENGINEX_LAB>/apfs-shadow-fixture.
type expected struct {
	Entries map[string]struct {
		Type    string `json:"type"`
		Size    int64  `json:"size"`
		SHA256  string `json:"sha256"`
		MtimeNs int64  `json:"mtime_ns"`
		Nlink   int    `json:"nlink"`
	} `json:"entries"`
	Skipped    map[string]int    `json:"skipped"`
	MinExtents map[string]int    `json:"min_extents"`
	Images     map[string]string `json:"images"`
}

func fixtureDir(t testing.TB) string {
	d := os.Getenv("APFS_SHADOW_FIXTURE")
	if d == "" && os.Getenv("ENGINEX_LAB") != "" {
		d = filepath.Join(os.Getenv("ENGINEX_LAB"), "apfs-shadow-fixture")
	}
	if _, err := os.Stat(filepath.Join(d, "expected.json")); d == "" || err != nil {
		t.Skip("no macOS APFS fixture: set APFS_SHADOW_FIXTURE (tools/apfs-shadow/make_macos_fixture.sh)")
	}
	return d
}

func openImage(t testing.TB, path string) (*os.File, int64) {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, _ := f.Stat()
	return f, st.Size()
}

func TestFixtureTree(t *testing.T) {
	dir := fixtureDir(t)
	var want expected
	raw, _ := os.ReadFile(filepath.Join(dir, "expected.json"))
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	f, size := openImage(t, filepath.Join(dir, "apfs-tree.img"))
	vol, err := Open(f, size, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("volume %q xid %d (block 0: %d), %d files, %d dirs, skipped %+v", vol.Name, vol.XID, vol.Block0, vol.Files, vol.Dirs, vol.Skipped)
	if vol.PartOff < 100<<20 {
		t.Errorf("APFS at byte %d: no EFI partition in front of it", vol.PartOff)
	}
	got := map[string]*Entry{}
	links := map[uint64]int{}
	vol.Walk(func(p string, e *Entry) { got[p] = e; links[e.Ino]++ })
	for p, w := range want.Entries {
		e := got[p]
		if e == nil {
			t.Errorf("missing %q", p)
			continue
		}
		if e.Dir != (w.Type == "dir") || e.Mtime != w.MtimeNs {
			t.Errorf("%q: dir=%v mtime=%d, want %s mtime=%d", p, e.Dir, e.Mtime, w.Type, w.MtimeNs)
		}
		if e.Dir {
			continue
		}
		h := sha256.New()
		if err := vol.ReadFile(f, e, h); err != nil {
			t.Fatal(err)
		}
		if e.Size != w.Size || hex.EncodeToString(h.Sum(nil)) != w.SHA256 || links[e.Ino] != w.Nlink {
			t.Errorf("%q: size %d links %d sha %x, want size %d links %d sha %s", p, e.Size, links[e.Ino], h.Sum(nil), w.Size, w.Nlink, w.SHA256)
		}
	}
	for p := range got {
		if _, ok := want.Entries[p]; !ok && !strings.HasPrefix(p, ".") {
			t.Errorf("unexpected entry %q", p)
		}
	}
	for p, n := range want.MinExtents {
		if len(got[p].Extents) < n {
			t.Errorf("%q has %d extents, want at least %d", p, len(got[p].Extents), n)
		}
	}
	if vol.Skipped.Decmpfs != want.Skipped["decmpfs"] || vol.Skipped.Symlink != want.Skipped["symlink"] || vol.Skipped.Encrypted != 0 || vol.Skipped.BadName != 0 {
		t.Errorf("skipped %+v, want %v", vol.Skipped, want.Skipped)
	}
	// The clone shares its blocks with the original; the sparse file has a hole.
	if a, b := got["Music/track-01.wav"], got["Music/Sets/clone-of-track-01.wav"]; a.Ino == b.Ino || a.Extents[0].Phys != b.Extents[0].Phys {
		t.Errorf("clone: inodes %d/%d, first blocks %d/%d", a.Ino, b.Ino, a.Extents[0].Phys, b.Extents[0].Phys)
	}
	if s := got["Music/sparse.bin"]; len(s.Extents) != 2 || s.Extents[1].Logical != 64<<20 {
		t.Errorf("sparse file extents: %+v", s.Extents)
	}
}

func TestFixtureRefusals(t *testing.T) {
	dir := fixtureDir(t)
	for img, needle := range map[string]string{
		"apfs-encrypted.img":   "is encrypted",
		"apfs-two-volumes.img": "2 volumes",
		"apfs-snapshot.img":    "snapshots",
	} {
		if _, err := os.Stat(filepath.Join(dir, img)); err != nil {
			t.Logf("%s is not in the fixture", img)
			continue
		}
		f, size := openImage(t, filepath.Join(dir, img))
		_, err := Open(f, size, DefaultLimits())
		if !IsRefusal(err) || !strings.Contains(err.Error(), needle) {
			t.Errorf("%s: %v, want a refusal with %q", img, err, needle)
		} else {
			t.Logf("%s: %v", img, err)
		}
	}
}
