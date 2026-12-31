package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const (
	starsPDB = "PIONEER/rekordbox/export.pdb"
	starsOne = "PIONEER/rekordbox/exportLibrary.db"
	starsKey = "r8gddnr4k847830ar6cqzbkk0el6qytmb3trbbx805jm74vez64i5o8fnrqryqls"
)

// starsOneLibrary writes the stick's exportLibrary.db: the songs of its export.pdb under other numbers (101 to 105), encrypted as
// rekordbox writes it, with the columns that count what a device changed.
func starsOneLibrary(t *testing.T, mount string, stars [5]byte, after time.Duration) {
	t.Helper()
	pdb, err := rekordbox.ReadPDB(filepath.Join(mount, starsPDB))
	if err != nil {
		t.Fatal(err)
	}
	// Begin with the test database: its pages keep the 80 bytes SQLCipher needs at their end.
	plain := filepath.Join(t.TempDir(), "plain.db")
	seed, err := os.ReadFile("../rekordbox/testdata/sqlcipher4_onelibrary_decrypted.db")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", plain)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`PRAGMA journal_mode=DELETE`)
	exec(`DROP TABLE content`)
	exec(`DROP TABLE cue`)
	exec(`CREATE TABLE content(content_id integer primary key, title varchar, bpmx100 integer, length integer, path varchar, samplingRate integer,
		djComment varchar, rating integer, analysisDataFilePath varchar, hasModified integer, cueUpdateCount integer, informationUpdateCount integer)`)
	exec(`CREATE TABLE cue(cue_id integer primary key, content_id integer, kind integer, colorTableIndex integer, cueComment varchar, isActiveLoop integer, beatLoopNumerator integer, beatLoopDenominator integer, inUsec integer, outUsec integer)`)
	for _, tr := range pdb.Tracks {
		exec(`INSERT INTO content(content_id,title,bpmx100,length,path,samplingRate,djComment,rating,analysisDataFilePath,hasModified) VALUES(?,?,?,?,?,?,?,?,?,0)`,
			100+tr.ID, tr.Title, int(tr.BPM*100), int(tr.Duration), tr.Path, tr.SampleRate, tr.Comment, stars[tr.ID-1], tr.AnalysisPath)
	}
	db.Close()
	raw, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	salt, err := rekordbox.ReadSQLCipherSalt("../rekordbox/testdata/sqlcipher4_onelibrary.db")
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := rekordbox.EncryptSQLCipher4(context.Background(), bytes.NewReader(raw), int64(len(raw)), &enc, salt, []byte(starsKey)); err != nil {
		t.Fatal(err)
	}
	testfixture.Write(t, mount, starsOne, enc.Bytes())
	at := time.Now().Add(after)
	if err := os.Chtimes(filepath.Join(mount, starsOne), at, at); err != nil {
		t.Fatal(err)
	}
}

// oneRows is every row of the content table of the stick's exportLibrary.db, by the song's number in export.pdb.
func oneRows(t *testing.T, mount string) map[int]map[string]string {
	t.Helper()
	f, err := os.Open(filepath.Join(mount, starsOne))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	var plain bytes.Buffer
	if err := rekordbox.DecryptSQLCipher4(context.Background(), f, st.Size(), &plain, []byte(starsKey)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "read.db")
	if err := os.WriteFile(path, plain.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT * FROM content`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := map[int]map[string]string{}
	for rows.Next() {
		values, into := make([]sql.NullString, len(cols)), make([]any, len(cols))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		row := map[string]string{}
		for i, c := range cols {
			row[c] = values[i].String
		}
		id, _ := strconv.Atoi(row["content_id"])
		out[id-100] = row
	}
	return out
}

func pdbStarsOf(t *testing.T, mount string) []int {
	t.Helper()
	lib, err := rekordbox.ReadPDB(filepath.Join(mount, starsPDB))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int, len(lib.Tracks))
	for _, tr := range lib.Tracks {
		out[tr.ID-1] = tr.Rating
	}
	return out
}

func oneStarsOf(t *testing.T, mount string) []int {
	t.Helper()
	rows := oneRows(t, mount)
	out := make([]int, len(rows))
	for id, row := range rows {
		out[id-1], _ = strconv.Atoi(row["rating"])
	}
	return out
}

// onUnit is the DJ on the unit: Engine writes the number into the row and its own trigger notes the time of the edit.
func onUnit(t *testing.T, mount string, song, rating int) {
	t.Helper()
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err := db.Exec(`UPDATE Track SET rating=? WHERE pdbImportKey=? OR pdbImportKey=?`, rating, song, 100+song); err != nil {
		t.Fatal(err)
	}
}

func unitRatings(t *testing.T, mount string) (out []string) {
	t.Helper()
	for _, r := range query(t, mount, `SELECT rating FROM Track ORDER BY path`) {
		out = append(out, r[0])
	}
	return out
}

func writeBack(t *testing.T, mount string) WriteBackResult {
	t.Helper()
	res, err := WriteBackCues(context.Background(), mount, WriteBackOptions{DateDir: "2026-12-27", SkipPreparingCheck: true})
	if err != nil {
		t.Fatalf("write-back: %v", err)
	}
	return res
}

// stickFiles is the hash and time of every file of the stick outside Engine's library.
func stickFiles(t *testing.T, mount string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(mount, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "Engine Library" || d.Name() == ".enginex-backup" {
				return filepath.SkipDir
			}
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(mount, p)
		out[rel] = fmt.Sprintf("%x %d", sha256.Sum256(raw), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func differingFiles(a, b map[string]string) (out []string) {
	for name := range a {
		if a[name] != b[name] {
			out = append(out, filepath.ToSlash(name))
		}
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			out = append(out, filepath.ToSlash(name)+" (new)")
		}
	}
	return out
}

func bothLibraries(t *testing.T, stars [5]byte) string {
	t.Helper()
	mount := stick(t)
	starsExport(t, mount, stars, 0)
	starsOneLibrary(t, mount, stars, 0)
	mountNow(t, mount, MountOptions{OnDemand: true})
	return mount
}

// Discussion 567: the stars a DJ gives on the unit stand in both libraries of the stick after the write-back, and nothing else changes.
func TestStarsGoBackToTheStick_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	// rekordbox's sort file beside export.pdb names rows by their place: nothing moves, so it stays good and untouched.
	testfixture.Write(t, mount, "PIONEER/rekordbox/exportExt.pdb", []byte("not read for stars"))
	writeBack(t, mount)
	pdbBefore, err := os.ReadFile(filepath.Join(mount, starsPDB))
	if err != nil {
		t.Fatal(err)
	}
	oneBefore, files := oneRows(t, mount), stickFiles(t, mount)

	onUnit(t, mount, 1, 100) // five stars
	onUnit(t, mount, 2, 0)   // taken away
	onUnit(t, mount, 3, 40)  // two where there were none
	res := writeBack(t, mount)
	if res.TracksChanged != 3 {
		t.Errorf("three songs have other stars, the pass says %+v", res)
	}
	want := []int{5, 0, 2, 4, 2}
	if got := pdbStarsOf(t, mount); !reflect.DeepEqual(got, want) {
		t.Errorf("export.pdb: %v, want %v", got, want)
	}
	if got := oneStarsOf(t, mount); !reflect.DeepEqual(got, want) {
		t.Errorf("exportLibrary.db: %v, want %v", got, want)
	}
	if got := differingFiles(files, stickFiles(t, mount)); !sameNames(got, starsPDB, starsOne) {
		t.Errorf("other files than the two libraries changed: %v", got)
	}

	// export.pdb: the three ratings, the page's and the file's edit numbers, the page's two counts and its row bits.
	after, err := os.ReadFile(filepath.Join(mount, starsPDB))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(pdbBefore) {
		t.Fatalf("export.pdb was %d bytes and is %d", len(pdbBefore), len(after))
	}
	const ps = testfixture.PageSize
	page := 2 * ps // the fixture's table of songs
	allowed := map[int]bool{}
	for _, at := range []int{20, 21, 22, 23, page + 16, page + 17, page + 18, page + 19, page + 32, page + 33, page + 34, page + 35, page + ps - 2, page + ps - 1} {
		allowed[at] = true
	}
	for i := 0; i < 3; i++ {
		allowed[page+40+int(binary.LittleEndian.Uint16(pdbBefore[page+ps-6-2*i:]))+89] = true
	}
	for i := range after {
		if after[i] != pdbBefore[i] && !allowed[i] {
			t.Errorf("export.pdb byte %d (page %d, at %d) changed", i, i/ps, i%ps)
		}
	}
	// exportLibrary.db: the rating of those rows and the row's own marks of a change.
	for id, row := range oneRows(t, mount) {
		for col, v := range row {
			old := oneBefore[id][col]
			switch {
			case v == old:
			case id <= 3 && col == "rating":
			case id <= 3 && col == "hasModified" && v == "1":
			case id <= 3 && col == "informationUpdateCount" && v == "1":
			default:
				t.Errorf("exportLibrary.db song %d: %s was %q and is %q", id, col, old, v)
			}
		}
	}
	for _, id := range []int{1, 2, 3} {
		if row := oneRows(t, mount)[id]; row["hasModified"] != "1" || row["informationUpdateCount"] != "1" {
			t.Errorf("song %d does not say that a device changed it: %v", id, row)
		}
	}

	// Nothing more to do: nothing is written and no library is read (the first pass after any write-back checks the backed-up files once).
	writeBack(t, mount)
	reads := 0
	old := writeBackReadLibsHook
	writeBackReadLibsHook = func() { reads++ }
	defer func() { writeBackReadLibsHook = old }()
	files = stickFiles(t, mount)
	if res := writeBack(t, mount); res.TracksChanged != 0 || res.FilesUpdated != 0 || res.BytesWritten != 0 || reads != 0 {
		t.Errorf("a second pass: %+v, libraries read %d times", res, reads)
	}
	if got := differingFiles(files, stickFiles(t, mount)); len(got) != 0 {
		t.Errorf("a second pass changed %v", got)
	}

	// The next insert finds the stick as it left it, and the unit keeps the stars.
	mountNow(t, mount, MountOptions{OnDemand: true})
	if got := unitRatings(t, mount); !reflect.DeepEqual(sorted(got), sorted([]string{"100", "0", "40", "80", "40"})) {
		t.Errorf("after the next insert the unit has %v", got)
	}
	// And back to what it was, in the same second as the previous edit.
	// Force the collision so the test doesn't depend on the wall clock.
	prev := query(t, mount, `SELECT lastEditTime FROM Track WHERE pdbImportKey IN (1,101)`)
	if len(prev) != 1 {
		t.Fatalf("expected one imported song, got %v", prev)
	}
	onUnit(t, mount, 1, 60)
	db := openStickDB(t, mount)
	_, err = db.Exec(`UPDATE Track SET lastEditTime=? WHERE pdbImportKey IN (1,101)`, prev[0][0])
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if res := writeBack(t, mount); res.TracksChanged != 1 {
		t.Fatalf("same-second edit: %+v", res)
	}
	if pdb, one := pdbStarsOf(t, mount), oneStarsOf(t, mount); pdb[0] != 3 || one[0] != 3 {
		t.Errorf("back to three stars: export.pdb %d, exportLibrary.db %d", pdb[0], one[0])
	}
}

// Exercise the direct ID lookup, majority filter (changes both from and
// to the common rating) and mixed-library scan without any performance blobs.
func TestDirtyCandidatesSameSecondRatings(t *testing.T) {
	const many = 3*candidateIDChunk + 20
	for _, tc := range []struct {
		name         string
		size, common int
		mixed        bool
	}{
		{"small", 12, 0, false},
		{"mostly unrated", many, 0, false},
		{"mostly five stars", many, 5, false},
		{"different edit times", many, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, lastEditTime INTEGER, rating INTEGER)`); err != nil {
				t.Fatal(err)
			}
			byID := make(map[int64]*rbstate.Track, tc.size)
			sess := &CueSession{}
			want := []int64{1, 2, 3, 4, 5}
			for i := 1; i <= tc.size; i++ {
				id := int64(i)
				tr := &rbstate.Track{Key: strconv.Itoa(i), EngineID: id, Edit: 88, Rating: tc.common}
				if tc.mixed && i > 12 {
					tr.Edit += id
				}
				byID[id] = tr
				edit := tr.Edit
				var rating any = tc.common * 20
				var path any = "track"
				switch i {
				case 1:
					rating = 60 // same second, new rating
				case 2:
					tr.Rating = 3 // back to the common rating
				case 3:
					tr.WriteBackPending = 1
				case 4:
					edit++ // a different edit
				case 5, 6:
					edit++
					sess.add(map[string]noted{tr.Key: {edit: edit}})
					if i == 5 {
						rating = 40 // seen in this session, but stars changed
					}
				case 7:
					rating = 3 // legacy row
				case 8:
					tr.Rating = -1
				case 9:
					tr.Native = true
					rating = 60
				case 10:
					path = nil
					rating = 60
				case 11:
					tr.Rating = 0
					rating = nil
				case 12:
					tr.Rating = 4
					rating = 80
				default:
					// More than one ID chunk of changes *to* the majority.
					if i > many-candidateIDChunk-1 && !tc.mixed {
						tr.Rating = 2
						want = append(want, id)
					}
				}
				if _, err := db.Exec(`INSERT INTO Track VALUES (?,?,?,?)`, id, path, edit, rating); err != nil {
					t.Fatal(err)
				}
			}
			var candidates []dbCandidate
			if err := queryDirtyCandidates(context.Background(), db, byID, sess, &candidates); err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, c := range candidates {
				got = append(got, c.engineID)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("dirty IDs = %v, want %v", got, want)
			}
		})
	}
}

// A stick with one library: the same, for each of the two.
func TestStarsGoBackToAStickWithOneLibrary_567(t *testing.T) {
	for _, library := range []string{"export.pdb", "exportLibrary.db"} {
		t.Run(library, func(t *testing.T) {
			mount := stick(t)
			starsExport(t, mount, [5]byte{3, 5, 0, 4, 2}, 0)
			if library == "exportLibrary.db" {
				starsOneLibrary(t, mount, [5]byte{3, 5, 0, 4, 2}, 0)
				if err := os.Remove(filepath.Join(mount, starsPDB)); err != nil {
					t.Fatal(err)
				}
			}
			mountNow(t, mount, MountOptions{OnDemand: true})
			writeBack(t, mount)
			onUnit(t, mount, 2, 20)
			writeBack(t, mount)
			got := []int{}
			if library == "export.pdb" {
				got = pdbStarsOf(t, mount)
			} else {
				got = oneStarsOf(t, mount)
			}
			if want := []int{3, 1, 0, 4, 2}; !reflect.DeepEqual(got, want) {
				t.Errorf("%v, want %v", got, want)
			}
		})
	}
}

// Nobody changed a star: whatever else Engine did to the rows, rekordbox's libraries are not written, and Engine's own songs never are.
func TestStarsNobodyChanged_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	writeBack(t, mount)
	db := openStickDB(t, mount)
	// A row an earlier version left with rekordbox's bare number, a song of Engine's own with stars, and rows Engine touched since.
	if _, err := db.Exec(`UPDATE Track SET rating=3 WHERE pdbImportKey IN (1,101)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(path,filename,rating,title) VALUES('../Engine Library/Music/mine.mp3','mine.mp3',80,'mine')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE Track SET lastEditTime=lastEditTime+100`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	files := stickFiles(t, mount)
	res := writeBack(t, mount)
	if res.TracksChanged != 0 || res.FilesUpdated != 0 {
		t.Errorf("%+v", res)
	}
	if got := differingFiles(files, stickFiles(t, mount)); len(got) != 0 {
		t.Errorf("changed: %v", got)
	}
}

// Stars changed on the unit and not written back yet, then a new export: the unit's stay when rekordbox did not touch the song, and go back.
func TestStarsSurviveANewExportThatLeftThemAlone_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	writeBack(t, mount)
	onUnit(t, mount, 1, 100)
	// rekordbox changes song 4 only.
	starsExport(t, mount, [5]byte{3, 5, 0, 1, 2}, time.Hour)
	starsOneLibrary(t, mount, [5]byte{3, 5, 0, 1, 2}, time.Hour)
	mountNow(t, mount, MountOptions{OnDemand: true})
	writeBack(t, mount)
	want := []int{5, 5, 0, 1, 2}
	if pdb, one := pdbStarsOf(t, mount), oneStarsOf(t, mount); !reflect.DeepEqual(pdb, want) || !reflect.DeepEqual(one, want) {
		t.Errorf("export.pdb %v, exportLibrary.db %v, want %v (unit %v)", pdb, one, want, unitRatings(t, mount))
	}
}

// The power goes at any step of the write-back: after the next insert and its pass both libraries and the unit have the DJ's stars, and every
// file is whole.
func TestStarsWriteBackThroughAPull_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	writeBack(t, mount)
	onUnit(t, mount, 1, 100)
	onUnit(t, mount, 2, 0)

	base := filepath.Dir(mount)
	stageDir := os.Getenv(rbstate.StageEnv)
	var cuts []string
	writeBackCut = func(step string) {
		at := filepath.Join(base, fmt.Sprintf("cut-%d", len(cuts)))
		copyTree(t, mount, filepath.Join(at, "stick"))
		if _, err := os.Stat(stageDir); err == nil {
			copyTree(t, stageDir, filepath.Join(at, "stage"))
		}
		cuts = append(cuts, step)
	}
	defer func() { writeBackCut = func(string) {} }()
	writeBack(t, mount)
	writeBackCut = func(string) {}
	// The order that makes a pull between the two libraries harmless: export.pdb first.
	steps := strings.Join(cuts, "\n")
	if p, o := strings.Index(steps, "renamed "+filepath.Join(mount, starsPDB)), strings.Index(steps, "renamed "+filepath.Join(mount, starsOne)); p < 0 || o < 0 || p > o {
		t.Fatalf("the libraries were replaced in this order:\n%s", steps)
	}
	want := []int{5, 0, 0, 4, 2}
	for i, step := range cuts {
		at := filepath.Join(base, fmt.Sprintf("cut-%d", i))
		t.Setenv(rbstate.StageEnv, filepath.Join(at, "stage"))
		again := filepath.Join(at, "stick")
		for _, name := range []string{starsPDB, starsOne} {
			if st, err := os.Stat(filepath.Join(again, name)); err != nil || st.Size() == 0 {
				t.Fatalf("cut %d (%s): %s is gone: %v", i, step, name, err)
			}
		}
		pdbStarsOf(t, again) // whole, whatever it holds
		oneStarsOf(t, again)
		CleanWriteBackLeftovers(again)
		mountNow(t, again, MountOptions{OnDemand: true})
		writeBack(t, again)
		if pdb, one := pdbStarsOf(t, again), oneStarsOf(t, again); !reflect.DeepEqual(pdb, want) || !reflect.DeepEqual(one, want) {
			t.Errorf("cut %d (%s): export.pdb %v, exportLibrary.db %v, want %v", i, step, pdb, one, want)
		}
		if got := unitRatings(t, again); !reflect.DeepEqual(sorted(got), sorted([]string{"100", "0", "0", "80", "40"})) {
			t.Errorf("cut %d (%s): the unit has %v", i, step, got)
		}
	}
}

func TestMixedTagsAndStarsWriteBackThroughAPull_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	writeBack(t, mount)
	onUnit(t, mount, 1, 100)
	db := openStickDB(t, mount)
	_, err := db.Exec(`UPDATE Track SET comment='Peak hour' WHERE pdbImportKey IN (1,101)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	base, stage := filepath.Dir(mount), os.Getenv(rbstate.StageEnv)
	var cuts []string
	writeBackCut = func(step string) {
		at := filepath.Join(base, fmt.Sprintf("mixed-cut-%d", len(cuts)))
		copyTree(t, mount, filepath.Join(at, "stick"))
		if _, err := os.Stat(stage); err == nil {
			copyTree(t, stage, filepath.Join(at, "stage"))
		}
		cuts = append(cuts, step)
	}
	defer func() { writeBackCut = func(string) {} }()
	r := writeBack(t, mount)
	writeBackCut = func(string) {}
	if r.FilesUpdated != 2 || !slices.Contains(cuts, "renamed "+filepath.Join(mount, starsOne)) ||
		!slices.Contains(cuts, "renamed "+filepath.Join(mount, starsPDB)) {
		t.Fatalf("did not exercise both publications: %+v, cuts=%v", r, cuts)
	}
	want := []int{5, 5, 0, 4, 2}
	for i, step := range cuts {
		at := filepath.Join(base, fmt.Sprintf("mixed-cut-%d", i))
		t.Setenv(rbstate.StageEnv, filepath.Join(at, "stage"))
		again := filepath.Join(at, "stick")
		CleanWriteBackLeftovers(again)
		mountNow(t, again, MountOptions{OnDemand: true})
		writeBack(t, again)
		lib, err := rekordbox.ReadPDB(filepath.Join(again, starsPDB))
		if err != nil {
			t.Fatal(err)
		}
		var classicComment string
		for _, tr := range lib.Tracks {
			if tr.ID == 1 {
				classicComment = tr.Comment
			}
		}
		pdb, one := pdbStarsOf(t, again), oneStarsOf(t, again)
		oneComment := oneRows(t, again)[1]["djComment"]
		if !slices.Equal(pdb, want) || !slices.Equal(one, want) || classicComment != "Peak hour" || oneComment != "Peak hour" {
			t.Errorf("cut %d (%s): classic=%v %q, OneLibrary=%v %q; want %v and Peak hour in both", i, step, pdb, classicComment, one, oneComment, want)
		}
	}
	t.Logf("checked %d interruption points", len(cuts))
}

func TestPartialStarsWriteKeepsIndependentTags(t *testing.T) {
	for _, tc := range []struct {
		name       string
		undo, tags bool
	}{
		{name: "stars_keep_classic_comment"},
		{name: "undo_partial_stars_keeps_classic_comment", undo: true},
		{name: "tags_keep_classic_stars", tags: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := stick(t)
			classic, one := [5]byte{3, 0, 0, 0, 0}, [5]byte{3, 0, 0, 0, 0}
			if tc.tags {
				classic[0] = 4
			}
			starsExport(t, m, classic, 0)
			starsOneLibrary(t, m, one, 0)
			pdb := filepath.Join(m, starsPDB)
			if !tc.tags {
				raw, err := rekordbox.RewritePDBMetadata(mustReadFile(t, pdb), map[uint32]rekordbox.Metadata{1: {Comment: "Classic only"}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(pdb, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			mountNow(t, m, MountOptions{OnDemand: true})
			if r := writeBack(t, m); r.FilesUpdated != 0 || r.PendingTargets != 0 {
				t.Fatalf("baseline: %+v", r)
			}
			wantStars, wantComment := 5, "Classic only"
			if tc.tags {
				db := openStickDB(t, m)
				_, err := db.Exec(`UPDATE Track SET comment='Deck edited' WHERE pdbImportKey IN (1,101)`)
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
				wantStars, wantComment = 4, "Deck edited"
			} else {
				onUnit(t, m, 1, 100)
			}
			journal := filepath.Join(m, starsOne+"-journal")
			testfixture.Write(t, m, starsOne+"-journal", []byte("busy"))
			checkClassic := func(pass int, pending int) {
				t.Helper()
				r := writeBack(t, m)
				if r.PendingTargets != pending || pending != 0 && r.OneLibraryUpdated {
					t.Fatalf("pass %d: %+v", pass, r)
				}
				lib, err := rekordbox.ReadPDB(pdb)
				if err != nil {
					t.Fatal(err)
				}
				for _, tr := range lib.Tracks {
					if tr.ID != 1 {
						continue
					}
					t.Logf("pass %d: pending=%d classic rating=%d comment=%q", pass, r.PendingTargets, tr.Rating, tr.Comment)
					if tr.Rating != wantStars || tr.Comment != wantComment {
						t.Errorf("pass %d: got %d stars and %q, want %d stars and %q", pass, tr.Rating, tr.Comment, wantStars, wantComment)
					}
					return
				}
				t.Fatal("song 1 is missing from the classic library")
			}
			checkClassic(1, 1)
			if tc.undo {
				onUnit(t, m, 1, 60)
				wantStars = 3
			}
			checkClassic(2, 1)
			if err := os.Remove(journal); err != nil {
				t.Fatal(err)
			}
			checkClassic(3, 0)
			oneStars, oneComment := wantStars, ""
			if tc.tags {
				oneStars, oneComment = 3, wantComment
			}
			if row := oneRows(t, m)[1]; row["rating"] != strconv.Itoa(oneStars) || row["djComment"] != oneComment {
				t.Errorf("OneLibrary has %s stars and %q; want %d stars and %q", row["rating"], row["djComment"], oneStars, oneComment)
			}
		})
	}
}

// exportLibrary.db cannot be written for now: export.pdb gets the stars, the other library when it can be, and a change taken back before
// that reaches the one that had it.
func TestStarsWaitForALibraryThatCannotBeWritten_567(t *testing.T) {
	for _, takenBack := range []bool{false, true} {
		t.Run(fmt.Sprintf("takenBack=%v", takenBack), func(t *testing.T) {
			mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
			writeBack(t, mount)
			onUnit(t, mount, 1, 100)
			journal := filepath.Join(mount, starsOne+"-journal")
			testfixture.Write(t, mount, starsOne+"-journal", []byte("a write that never ended"))
			writeBack(t, mount)
			if got := pdbStarsOf(t, mount); got[0] != 5 {
				t.Fatalf("export.pdb: %v", got)
			}
			if got := oneStarsOf(t, mount); got[0] != 3 {
				t.Fatalf("exportLibrary.db was written with a journal beside it: %v", got)
			}
			want := 5
			if takenBack {
				onUnit(t, mount, 1, 60)
				want = 3
				writeBack(t, mount)
				if got := pdbStarsOf(t, mount); got[0] != 3 {
					t.Fatalf("taken back, export.pdb: %v", got)
				}
			}
			if err := os.Remove(journal); err != nil {
				t.Fatal(err)
			}
			writeBack(t, mount)
			if pdb, one := pdbStarsOf(t, mount), oneStarsOf(t, mount); pdb[0] != want || one[0] != want {
				t.Errorf("export.pdb %d, exportLibrary.db %d, want %d", pdb[0], one[0], want)
			}
		})
	}
}

func sameNames(got []string, want ...string) bool {
	return reflect.DeepEqual(sorted(got), sorted(want))
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	slices.Sort(out)
	return out
}

// The DJ changed the stars on the unit and rekordbox changed them too before they went back: rekordbox's, one line in the log, and nothing
// of the unit's is written over them.
func TestStarsChangedOnBothSides_567(t *testing.T) {
	mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
	writeBack(t, mount)
	onUnit(t, mount, 1, 100) // five on the unit
	onUnit(t, mount, 2, 20)  // one on the unit, rekordbox leaves this song alone
	starsExport(t, mount, [5]byte{1, 5, 0, 4, 2}, time.Hour)
	starsOneLibrary(t, mount, [5]byte{1, 5, 0, 4, 2}, time.Hour)
	out := captureLog(t)
	mountNow(t, mount, MountOptions{OnDemand: true})
	if got := unitRatings(t, mount); !reflect.DeepEqual(sorted(got), sorted([]string{"20", "20", "0", "80", "40"})) {
		t.Errorf("the unit: %v", got)
	}
	if n := strings.Count(out.String(), "changed on the unit and in rekordbox"); n != 1 {
		t.Errorf("%d lines about it:\n%s", n, out)
	}
	writeBack(t, mount)
	want := []int{1, 1, 0, 4, 2}
	if pdb, one := pdbStarsOf(t, mount), oneStarsOf(t, mount); !reflect.DeepEqual(pdb, want) || !reflect.DeepEqual(one, want) {
		t.Errorf("export.pdb %v, exportLibrary.db %v, want %v", pdb, one, want)
	}
}

// The stars went back to the stick, and rekordbox then exports the song with its own old number again: the stick says that number, and so does the
// unit. The row's contents are those of the first import again, which must not count as nothing to do (found with the real Engine).
func TestStarsRekordboxExportsItsOldNumberAgain_567(t *testing.T) {
	for _, onDemand := range []bool{true, false} {
		t.Run(fmt.Sprintf("onDemand=%v", onDemand), func(t *testing.T) {
			o := MountOptions{OnDemand: onDemand}
			mount := bothLibraries(t, [5]byte{3, 5, 0, 4, 2})
			writeBack(t, mount)
			onUnit(t, mount, 1, 100)
			onUnit(t, mount, 2, 0)
			writeBack(t, mount)
			if got := pdbStarsOf(t, mount); got[0] != 5 || got[1] != 0 {
				t.Fatalf("written back: %v", got)
			}
			starsExport(t, mount, [5]byte{3, 5, 0, 4, 2}, time.Hour)
			starsOneLibrary(t, mount, [5]byte{3, 5, 0, 4, 2}, time.Hour)
			mountNow(t, mount, o)
			if got := unitRatings(t, mount); !reflect.DeepEqual(sorted(got), sorted([]string{"60", "100", "0", "80", "40"})) {
				t.Errorf("the unit has %v, the stick rekordbox's numbers again", got)
			}
			files := stickFiles(t, mount)
			writeBack(t, mount)
			if got := differingFiles(files, stickFiles(t, mount)); len(got) != 0 {
				t.Errorf("written over rekordbox's: %v", got)
			}
		})
	}
}
