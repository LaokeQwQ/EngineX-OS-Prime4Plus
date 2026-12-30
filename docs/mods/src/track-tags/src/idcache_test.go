package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type idxTestRow struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

// idxTestScript builds an Engine-like m.db. With "wal" it leaves uncheckpointed rows in m.db-wal
// (the process exits without closing the connection).
const idxTestScript = `
import sqlite3, sys, json, os
db, mode = sys.argv[1], sys.argv[2]
rows = json.load(sys.stdin)
con = sqlite3.connect(db)
if mode == "wal":
    con.execute("PRAGMA journal_mode=WAL"); con.execute("PRAGMA wal_autocheckpoint=0")
con.execute("CREATE TABLE IF NOT EXISTS Track (id INTEGER PRIMARY KEY AUTOINCREMENT, playOrder INTEGER, path TEXT, filename TEXT, title TEXT, artist TEXT, genre TEXT, comment TEXT, label TEXT, CONSTRAINT C_path UNIQUE (path))")
con.execute("CREATE TABLE IF NOT EXISTS Information (id INTEGER PRIMARY KEY, uuid TEXT)")
con.commit()
for r in rows:
    con.execute("INSERT INTO Track(path, filename, title, artist) VALUES (?,?,?,?)", (r["path"], os.path.basename(r["path"]), r["title"], r["artist"]))
con.commit()
if mode == "wal":
    sys.stdout.flush(); os._exit(0)
con.close()
`

func idxNeedPython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
}

func idxTestRunPy(t *testing.T, db, mode string, rows []idxTestRow) {
	t.Helper()
	b, _ := json.Marshal(rows)
	cmd := exec.Command("python3", "-I", "-c", idxTestScript, db, mode)
	cmd.Stdin = strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("python: %v\n%s", err, out)
	}
}

// idxTestDrive makes a drive folder with "Engine Library/Database2/m.db" holding rows.
func idxTestDrive(t *testing.T, parent, name string, rows []idxTestRow) string {
	t.Helper()
	drive := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Join(drive, "Engine Library", "Database2"), 0o755); err != nil {
		t.Fatal(err)
	}
	idxTestRunPy(t, idxDBPath(drive), "plain", rows)
	return drive
}

func idxReset() {
	idxWait()
	pendingCacheMu.Lock()
	pendingCache = map[string]*pendingCached{}
	pendingCacheMu.Unlock()
	idxMu.Lock()
	idxLibs = map[string]*idxLibrary{}
	idxMu.Unlock()
}

func idxBuildCount() int {
	idxBuildsMu.Lock()
	defer idxBuildsMu.Unlock()
	return idxBuilds
}

func idxResult(drive string, id int64, err error) string {
	if err != nil {
		return "err: " + err.Error()
	}
	return fmt.Sprintf("%s #%d", drive, id)
}

func idxCompare(t *testing.T, file string) string {
	t.Helper()
	d1, id1, e1 := exactTrackID(file)
	d2, id2, e2 := idIndexLookup(file)
	r1, r2 := idxResult(d1, id1, e1), idxResult(d2, id2, e2)
	if r1 != r2 {
		t.Errorf("%s: exactTrackID %q, idIndexLookup %q", file, r1, r2)
	}
	return r2
}

func idxCopy(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestIdIndexMatchesExactOnSqltDBs(t *testing.T) {
	b, err := os.ReadFile("/tmp/sqlt/answers.json")
	if err != nil {
		t.Skip("no test databases in /tmp/sqlt")
	}
	var answers map[string]map[string][]int64
	if err := json.Unmarshal(b, &answers); err != nil {
		t.Fatal(err)
	}
	idxReset()
	names := make([]string, 0, len(answers))
	for n := range answers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		drive := filepath.Join(t.TempDir(), "USB")
		os.MkdirAll(filepath.Join(drive, "Engine Library", "Database2"), 0o755)
		idxCopy(t, "/tmp/sqlt/"+name, idxDBPath(drive))
		if _, err := os.Stat("/tmp/sqlt/" + name + "-wal"); err == nil {
			idxCopy(t, "/tmp/sqlt/"+name+"-wal", idxDBPath(drive)+"-wal")
		}
		probes := []string{}
		for p := range answers[name] {
			probes = append(probes, p)
		}
		for i := 0; i < 15; i++ { // some more ordinary tracks, present or deleted
			k := i * 523
			probes = append(probes, fmt.Sprintf("../Contents/Artist %d/Album %d/Track %d.mp3", k%300, k%37, k))
		}
		sort.Strings(probes)
		for _, p := range probes {
			file := filepath.Join(drive, normLibPath(p))
			got := idxCompare(t, file)
			if want, ok := answers[name][p]; ok {
				exp := "err: this file isn't in the drive's Engine library (yet)"
				if len(want) == 1 {
					exp = fmt.Sprintf("%s #%d", drive, want[0])
				}
				if got != exp {
					t.Errorf("%s %q: got %q, want %q", name, p, got, exp)
				}
			}
			// Case-insensitive like exactTrackID (checked against it in TestIdIndexCreatedDB).
			d, id, err := idIndexLookup(filepath.Join(drive, strings.ToUpper(normLibPath(p))))
			if up := idxResult(d, id, err); up != got {
				t.Errorf("%s %q upper case: %q, want %q", name, p, up, got)
			}
		}
	}
}

func TestIdIndexCreatedDB(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	drive := idxTestDrive(t, t.TempDir(), "USB", []idxTestRow{
		{"../Contents/A/One.mp3", "One", "Artist A"},            // 1
		{"../Contents/Dup/x.mp3", "Dup lower", "D"},             // 2
		{"../Contents/DUP/X.MP3", "Dup upper", "D"},             // 3
		{"../../Contents/B/Two.mp3", "Two", "Artist B"},         // 4: climbs out of the drive from the library folder: never matches
		{"..\\Contents\\C\\Three.flac", "Three", "Artist C"},    // 5: backslashes
		{"../Contents/Mixed Case/Four.MP3", "Four", "Artist D"}, // 6
		{"Engine Library Local/Five.mp3", "Five", ""},           // 7: inside the library folder
		{"../Contents/T/../Six.mp3", "Six", "Artist F"},         // 8: dot-dot inside
		{"../Contents/Tri/a.mp3", "a1", ""},                     // 9
		{"../Contents/tri/A.mp3", "a2", ""},                     // 10
		{"../Contents/TRI/a.mp3", "a3", ""},                     // 11
	})
	cases := map[string]string{
		"Contents/A/One.mp3":                           drive + " #1",
		"contents/a/one.MP3":                           drive + " #1",
		"Contents/Dup/x.mp3":                           "err: the Engine library lists this file 2 times, so it can't tell which entry to change",
		"Contents/B/Two.mp3":                           "err: this file isn't in the drive's Engine library (yet)",
		"Contents/C/Three.flac":                        drive + " #5",
		"Contents/mixed case/four.mp3":                 drive + " #6",
		"Engine Library/Engine Library Local/Five.mp3": drive + " #7",
		"Contents/Six.mp3":                             drive + " #8",
		"Contents/Tri/a.mp3":                           "err: the Engine library lists this file 3 times, so it can't tell which entry to change",
		"Contents/Nope.mp3":                            "err: this file isn't in the drive's Engine library (yet)",
	}
	for rel, want := range cases {
		got := idxCompare(t, filepath.Join(drive, rel))
		if got != want {
			t.Errorf("%s: got %q, want %q", rel, got, want)
		}
	}
	if _, _, _, ok := idIndexInfo(drive, 4); ok {
		t.Error("info 4: a path outside the drive must not be indexed")
	}
	if _, _, rel, ok := idIndexInfo(drive, 5); !ok || rel != "Contents/C/Three.flac" {
		t.Errorf("info 5: %q %v", rel, ok)
	}
	if _, _, _, ok := idIndexInfo(drive, 999); ok {
		t.Error("info for a missing id")
	}
	if _, _, _, ok := idIndexInfo(filepath.Join(t.TempDir(), "nodrive"), 1); ok {
		t.Error("info without a library")
	}
	// No library at all: same error as exactTrackID.
	idxCompare(t, filepath.Join(t.TempDir(), "x", "y.mp3"))
	// A Track table without a path column.
	bad := filepath.Join(t.TempDir(), "BAD")
	os.MkdirAll(filepath.Join(bad, "Engine Library", "Database2"), 0o755)
	cmd := exec.Command("python3", "-I", "-c", "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute('CREATE TABLE Track(id INTEGER PRIMARY KEY, title TEXT)'); c.commit()", idxDBPath(bad))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	idxCompare(t, filepath.Join(bad, "Contents", "a.mp3"))
	// A file that isn't a database.
	junk := filepath.Join(t.TempDir(), "JUNK")
	os.MkdirAll(filepath.Join(junk, "Engine Library", "Database2"), 0o755)
	os.WriteFile(idxDBPath(junk), []byte("not a database at all"), 0o644)
	if _, _, err := idIndexLookup(filepath.Join(junk, "Contents", "a.mp3")); err == nil || !strings.HasPrefix(err.Error(), "couldn't read the Engine library") {
		t.Errorf("junk db: %v", err)
	}
}

func TestIdIndexCacheReuseAndRebuild(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	drive := idxTestDrive(t, t.TempDir(), "USB", []idxTestRow{{"../Contents/a.mp3", "A", "X"}})
	db := idxDBPath(drive)
	lookup := func(rel string) string {
		d, id, err := idIndexLookup(filepath.Join(drive, rel))
		return idxResult(d, id, err)
	}
	n0 := idxBuildCount()
	lookup("Contents/a.mp3")
	if idxBuildCount() != n0+1 {
		t.Fatal("first lookup didn't build")
	}
	for i := 0; i < 5; i++ {
		lookup("Contents/a.mp3")
		lookup("Contents/none.mp3")
		idIndexInfo(drive, 1)
	}
	if idxBuildCount() != n0+1 {
		t.Fatalf("unchanged library rebuilt: %d builds", idxBuildCount()-n0)
	}
	// touch: rebuild once.
	future := time.Now().Add(time.Hour)
	os.Chtimes(db, future, future)
	lookup("Contents/a.mp3")
	lookup("Contents/a.mp3")
	if idxBuildCount() != n0+2 {
		t.Fatalf("touch: %d builds", idxBuildCount()-n0)
	}
	// New rows in a WAL that appears: found after a rebuild.
	idxTestRunPy(t, db, "wal", []idxTestRow{{"../Contents/b.mp3", "B", "Y"}})
	if _, err := os.Stat(db + "-wal"); err != nil {
		t.Skip("python left no WAL behind")
	}
	if got := lookup("Contents/b.mp3"); got != drive+" #2" {
		t.Fatalf("after WAL appeared: %s", got)
	}
	if idxBuildCount() != n0+3 {
		t.Fatalf("wal appeared: %d builds", idxBuildCount()-n0)
	}
	if title, _, _, ok := idIndexInfo(drive, 2); !ok || title != "B" {
		t.Fatalf("info from WAL: %q %v", title, ok)
	}
	// Appending to the WAL (a torn frame): rebuild, same answers.
	f, _ := os.OpenFile(db+"-wal", os.O_APPEND|os.O_WRONLY, 0)
	f.Write(make([]byte, 100))
	f.Close()
	if got := lookup("Contents/b.mp3"); got != drive+" #2" {
		t.Fatalf("after WAL append: %s", got)
	}
	if idxBuildCount() != n0+4 {
		t.Fatalf("wal append: %d builds", idxBuildCount()-n0)
	}
	// Same size, same mtime, different WAL salts: still noticed.
	st, _ := os.Stat(db + "-wal")
	f, _ = os.OpenFile(db+"-wal", os.O_WRONLY, 0)
	f.WriteAt([]byte{1, 2, 3, 4}, 16)
	f.Close()
	os.Chtimes(db+"-wal", st.ModTime(), st.ModTime())
	lookup("Contents/b.mp3")
	if idxBuildCount() != n0+5 {
		t.Fatalf("wal header change: %d builds", idxBuildCount()-n0)
	}
	// WAL disappears: rebuild, its rows are gone.
	os.Remove(db + "-wal")
	os.Remove(db + "-shm")
	if got := lookup("Contents/b.mp3"); !strings.Contains(got, "isn't in the drive's Engine library") {
		t.Fatalf("after WAL removed: %s", got)
	}
	if got := lookup("Contents/a.mp3"); got != drive+" #1" {
		t.Fatalf("after WAL removed: %s", got)
	}
	if idxBuildCount() != n0+6 {
		t.Fatalf("wal removed: %d builds", idxBuildCount()-n0)
	}
	// m.db disappears: an error, nothing cached.
	os.Rename(db, db+".away")
	if got := lookup("Contents/a.mp3"); !strings.HasPrefix(got, "err:") {
		t.Fatalf("library gone: %s", got)
	}
	os.Rename(db+".away", db)
	if got := lookup("Contents/a.mp3"); got != drive+" #1" {
		t.Fatalf("library back: %s", got)
	}
}

func TestIdIndexEvictsOldest(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	parent := t.TempDir()
	var drives []string
	for i := 0; i < idxMaxLibraries+2; i++ {
		d := idxTestDrive(t, parent, fmt.Sprintf("D%d", i), []idxTestRow{{"../Contents/a.mp3", fmt.Sprint(i), ""}})
		drives = append(drives, d)
		if _, _, err := idIndexLookup(filepath.Join(d, "Contents/a.mp3")); err != nil {
			t.Fatal(err)
		}
		// Keep D0 in use, so it isn't the oldest.
		idIndexInfo(drives[0], 1)
	}
	idxMu.Lock()
	n := len(idxLibs)
	_, has0 := idxLibs[drives[0]]
	_, has1 := idxLibs[drives[1]]
	idxMu.Unlock()
	if n != idxMaxLibraries || !has0 || has1 {
		t.Fatalf("cached %d libraries, D0 %v, D1 %v", n, has0, has1)
	}
	for i, d := range drives {
		if title, _, _, ok := idIndexInfo(d, 1); !ok || title != fmt.Sprint(i) {
			t.Errorf("drive %d: %q %v", i, title, ok)
		}
	}
}

func TestIdIndexConcurrent(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	drive := idxTestDrive(t, t.TempDir(), "USB", []idxTestRow{{"../Contents/a.mp3", "A", ""}, {"../Contents/b.mp3", "B", ""}})
	done := make(chan string)
	for i := 0; i < 8; i++ {
		go func(i int) {
			rel := []string{"Contents/a.mp3", "Contents/b.mp3"}[i%2]
			for j := 0; j < 50; j++ {
				if _, id, err := idIndexLookup(filepath.Join(drive, rel)); err != nil || id != int64(i%2+1) {
					done <- fmt.Sprintf("%s: %d %v", rel, id, err)
					return
				}
			}
			done <- ""
		}(i)
	}
	for i := 0; i < 8; i++ {
		if s := <-done; s != "" {
			t.Error(s)
		}
	}
}
