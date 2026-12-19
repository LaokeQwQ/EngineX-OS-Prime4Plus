package djay

import (
	"database/sql"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestMalformedSQLiteInputs exercises the read-only import boundary with files
// that can be supplied by an untrusted removable drive. Discover intentionally
// treats an unreadable candidate as an absent library; it must not panic.
func TestMalformedSQLiteInputs(t *testing.T) {
	cases := [][]byte{
		nil,
		[]byte("SQLite format 3\x00"),
		[]byte("not a sqlite database"),
		[]byte(strings.Repeat("x", 1<<20)),
	}
	for i, data := range cases {
		t.Run("corrupt_"+strconv.Itoa(i), func(t *testing.T) {
			mount := t.TempDir()
			path := filepath.Join(mount, "djay Media Library", "djay_music_library.db")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			mustNotPanic(t, func() {
				libs, err := Discover(mount)
				if err != nil || len(libs) != 0 {
					t.Fatalf("corrupt database was accepted: libs=%d err=%v", len(libs), err)
				}
			})
		})
	}
}

func TestMalformedSQLiteSchemasAndValues(t *testing.T) {
	mount := t.TempDir()
	path := filepath.Join(mount, "djay_music_library.db")
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE tracks (id TEXT, path TEXT, bpm TEXT, duration TEXT, beatgrid_offset TEXT); CREATE TABLE cues (track_id TEXT, position TEXT, label BLOB); CREATE TABLE loops (track_id TEXT, start TEXT, length TEXT); INSERT INTO tracks VALUES (NULL, NULL, 'NaN', 'Inf', '-Inf')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	mustNotPanic(t, func() {
		libs, err := Discover(mount)
		if err != nil {
			t.Fatalf("malformed schema returned an unexpected top-level error: %v", err)
		}
		if len(libs) > 1 || (len(libs) == 1 && len(libs[0].Tracks) != 0) {
			t.Fatalf("row with NULL path produced tracks: libs=%d", len(libs))
		}
	})

	// A database with no track table is malformed but common on partially copied USB media.
	mount2 := t.TempDir()
	path2 := filepath.Join(mount2, "djay_music_library.db")
	u2 := url.URL{Scheme: "file", Path: filepath.ToSlash(path2)}
	db2, err := sql.Open("sqlite", u2.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`CREATE TABLE unrelated (value BLOB)`); err != nil {
		db2.Close()
		t.Fatal(err)
	}
	if err := db2.Close(); err != nil {
		t.Fatal(err)
	}
	mustNotPanic(t, func() {
		if libs, err := Discover(mount2); err != nil || len(libs) != 0 {
			t.Fatalf("missing tracks table was accepted: libs=%d err=%v", len(libs), err)
		}
	})

	// Required columns may be absent in an older or partially copied schema.
	mount3 := t.TempDir()
	audio := filepath.Join(mount3, "only-path.mp3")
	if err := os.WriteFile(audio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	path3 := filepath.Join(mount3, "djay_music_library.db")
	u3 := url.URL{Scheme: "file", Path: filepath.ToSlash(path3)}
	db3, err := sql.Open("sqlite", u3.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db3.Exec(`CREATE TABLE tracks (id TEXT, path TEXT); INSERT INTO tracks VALUES ('minimal', 'only-path.mp3')`); err != nil {
		db3.Close()
		t.Fatal(err)
	}
	if err := db3.Close(); err != nil {
		t.Fatal(err)
	}
	mustNotPanic(t, func() {
		libs, err := Discover(mount3)
		if err != nil || len(libs) != 1 || len(libs[0].Tracks) != 1 {
			t.Fatalf("minimal missing-column schema was not handled: libs=%d err=%v", len(libs), err)
		}
	})
}

func TestMalformedM3UMetadata(t *testing.T) {
	mount := t.TempDir()
	audio := filepath.Join(mount, "Music", "safe.mp3")
	if err := os.MkdirAll(filepath.Dir(audio), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3u := filepath.Join(mount, "djay", "broken.m3u8")
	if err := os.MkdirAll(filepath.Dir(m3u), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "#EXTM3U\n#EXTINF:NaN,\x00title\n#EXTDJAY:BPM=NaN,BEATGRID_OFFSET=Inf,CUES=0:NaN:\x00bplist00;1:-Inf:bad,LOOPS=0:NaN:Inf:yap\n../outside.mp3\n" +
		"Music/safe.mp3\n#EXTDJAY:BPM=-1,CUES=999999999999999999999:1:oversized\nMusic/safe.mp3\n"
	if err := os.WriteFile(m3u, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	mustNotPanic(t, func() {
		libs, err := Discover(mount)
		if err != nil {
			t.Fatal(err)
		}
		if len(libs) != 1 || len(libs[0].Tracks) == 0 {
			t.Fatalf("valid track in malformed playlist was lost: libs=%d", len(libs))
		}
	})

	// Exercise large metadata and binary-plist/YapDatabase-looking opaque blobs.
	large := strings.Repeat("A", 1<<20)
	mustNotPanic(t, func() {
		parseExtDjay("BPM=128,CUES=0:1:" + large + ",\x00bplist00,YAPDATABASE")
		parseM3UCues("0:1:" + large)
		parseM3ULoops("0:1:2:" + large)
	})
}

func TestResolveTrackPathRejectsTraversalAndSymlinks(t *testing.T) {
	mount := t.TempDir()
	inside := filepath.Join(mount, "Music", "safe.mp3")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(mount), "outside.mp3")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(outside)

	for _, raw := range []string{"../outside.mp3", "../../etc/passwd", "Music/\x00safe.mp3", "file://" + url.PathEscape("../outside.mp3")} {
		if _, _, ok := resolveTrackPath(mount, raw); ok {
			t.Errorf("path traversal was accepted: %q", raw)
		}
	}
	link := filepath.Join(mount, "Music", "link.mp3")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, ok := resolveTrackPath(mount, "Music/link.mp3"); ok {
		t.Error("symlink escaping mount was accepted")
	}
	if _, _, ok := resolveTrackPath(mount, "Music/safe.mp3"); !ok {
		t.Error("regular in-mount file was rejected")
	}
}

func TestMalformedNumericMetadataIsNonPanicking(t *testing.T) {
	mustNotPanic(t, func() {
		bpm, _, offset, cues, loops := parseExtDjay("BPM=NaN,BEATGRID_OFFSET=Inf,CUES=0:-Inf:x,LOOPS=0:-1:-2:x")
		if !math.IsNaN(bpm) || !math.IsInf(offset, 1) || len(cues) != 1 || len(loops) != 1 {
			t.Fatalf("unexpected parser result: bpm=%v offset=%v cues=%v loops=%v", bpm, offset, cues, loops)
		}
	})
}

func FuzzParseExtDjay(f *testing.F) {
	for _, seed := range []string{"BPM=128,CUES=0:1000:Intro", "bplist00", "YAPDATABASE\x00", "BPM=NaN,LOOPS=0:Inf:-1"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		parseExtDjay(input)
	})
}

func FuzzParseM3UMetadata(f *testing.F) {
	for _, seed := range []string{"0:1000:Intro;1:2000:Drop", "bplist00\x00\xff", "0:NaN:\x00YAP"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		parseM3UCues(input)
		parseM3ULoops(input)
	})
}

func mustNotPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic for malformed input: %v", r)
		}
	}()
	fn()
}
