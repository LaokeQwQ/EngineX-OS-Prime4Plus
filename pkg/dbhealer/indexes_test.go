package dbhealer

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// loseFromIndex makes of the library at path what a change that was cut off makes of it: the table holds a value the index does not.
// The index is taken out of the schema while the row is changed, and put back with the pages it had.
func loseFromIndex(t *testing.T, path, index, column string, set any, id int) {
	t.Helper()
	db := openPlain(t, path)
	var table, was string
	var root int
	if err := db.QueryRow("SELECT tbl_name, rootpage, sql FROM sqlite_master WHERE name=?", index).Scan(&table, &root, &was); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "PRAGMA writable_schema=ON")
	mustExec(t, db, "DELETE FROM sqlite_master WHERE name=?", index)
	mustExec(t, db, "PRAGMA writable_schema=RESET")
	mustExec(t, db, "UPDATE Track SET "+column+"=? WHERE id=?", set, id)
	mustExec(t, db, "PRAGMA writable_schema=ON")
	mustExec(t, db, "INSERT INTO sqlite_master(type,name,tbl_name,rootpage,sql) VALUES('index',?,?,?,?)", index, table, root, was)
	mustExec(t, db, "PRAGMA writable_schema=RESET")
	db.Close()
	db = openPlain(t, path)
	defer db.Close()
	var quick, full string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&quick); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&full); err != nil {
		t.Fatal(err)
	}
	if quick != "ok" || full == "ok" {
		t.Fatalf("the library is not broken as wanted: quick_check %q, integrity_check %q", quick, full)
	}
}

func openPlain(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func said(t *testing.T, path, query string, args ...any) string {
	t.Helper()
	db := openPlain(t, path)
	defer db.Close()
	var s string
	if err := db.QueryRow(query, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

// notUnique leaves the library with an index that says each comment stands once, and two songs with the same one.
func notUnique(t *testing.T, path string) {
	t.Helper()
	db := openPlain(t, path)
	mustExec(t, db, "CREATE INDEX index_once ON Track(comment)")
	mustExec(t, db, "UPDATE Track SET comment='twice' WHERE id IN (4,5)")
	mustExec(t, db, "PRAGMA writable_schema=ON")
	mustExec(t, db, "UPDATE sqlite_master SET sql='CREATE UNIQUE INDEX index_once ON Track(comment)' WHERE name='index_once'")
	mustExec(t, db, "PRAGMA writable_schema=RESET")
	db.Close()
	if got := said(t, path, "PRAGMA quick_check"); got != "ok" {
		t.Fatalf("quick_check: %s", got)
	}
}

// eject is what the mount hook does at a proper Eject.
func eject(mount string) { NoteEjected(mount) }

// A library too large for the comparison is checked as before, at the same insertion: not left unchecked, and not tried again at the next.
func TestAComparisonThatTakesTooLongLeavesTheCheck(t *testing.T) {
	mount, _ := checkedLibrary(t, 20)
	defer func(d time.Duration) { slowFrom = d }(slowFrom)
	slowFrom = 2 * time.Second // the comparison alone takes longer than that here
	begun := 0
	beforeIndexCompare = func(half context.Context) { begun++; <-half.Done() }
	defer func() { beforeIndexCompare = nil }()
	for n := range 2 {
		// The comparison never comes to its end, and takes half of this; the check behind it has the rest.
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		r, err := HealMountDataOnlyContext(ctx, mount, 0)
		cancel()
		if err != nil || !r.Healthy || r.BaseHealDeferred {
			t.Fatalf("insertion %d: healthy %v, deferred %v, %v %v", n+1, r.Healthy, r.BaseHealDeferred, err, r.Warnings)
		}
	}
	if begun != 1 {
		t.Fatalf("the comparison was begun %d times", begun)
	}
	if _, err := os.Lstat(checkTriedPath(mount)); !os.IsNotExist(err) {
		t.Fatalf("the check itself is noted as too long: %v", err)
	}
}

// A drive pulled while a star was saved: the table has the star and the index does not. quick_check calls that sound, the song is
// missing from the list sorted by stars, and the next change to it ends in "malformed".
func TestAnIndexThatLostARowIsMadeAnew(t *testing.T) {
	mount, path := checkedLibrary(t, 20)
	insert(t, mount) // and no Eject: the drive is pulled
	loseFromIndex(t, path, "index_Track_rating", "rating", 80, 3)
	r := insert(t, mount)
	if len(r.IndexesRebuilt) != 1 || r.IndexesRebuilt[0] != "index_Track_rating" || r.RestoredFromBackup {
		t.Fatalf("rebuilt %v, restored %v, warnings %v", r.IndexesRebuilt, r.RestoredFromBackup, r.Warnings)
	}
	if got := said(t, path, "PRAGMA integrity_check"); got != "ok" {
		t.Fatalf("integrity_check: %s", got)
	}
	if got := said(t, path, "SELECT rating FROM Track WHERE id=3"); got != "80" {
		t.Fatalf("the star is %s", got)
	}
}

// The comparison reads every row once per index. A drive that comes back as it was ejected is not compared; one that was pulled, or that
// something else wrote to, is.
func TestOnlyADriveThatWasNotEjectedIsCompared(t *testing.T) {
	mount, path := checkedLibrary(t, 20)
	compared := 0
	beforeIndexCompare = func(context.Context) { compared++ }
	defer func() { beforeIndexCompare = nil }()

	insert(t, mount)
	if compared != 1 {
		t.Fatalf("a drive never seen: compared %d times", compared)
	}
	insert(t, mount)
	if compared != 2 {
		t.Fatalf("a pulled drive: compared %d times in all", compared)
	}
	eject(mount)
	insert(t, mount)
	eject(mount)
	insert(t, mount)
	if compared != 2 {
		t.Fatalf("ejected and unchanged: compared %d times in all", compared)
	}
	eject(mount)
	db := openPlain(t, path)
	mustExec(t, db, "UPDATE Track SET comment='from a computer' WHERE id=1")
	db.Close()
	insert(t, mount)
	if compared != 3 {
		t.Fatalf("changed elsewhere: compared %d times in all", compared)
	}
	// A record that was not marked in use belongs to no insertion: an Eject does not write one.
	record := filepath.Join(mount, verifiedFile)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	eject(mount)
	if _, err := os.Lstat(record); !os.IsNotExist(err) {
		t.Fatalf("an Eject wrote a record for a library nothing had compared: %v", err)
	}
}

// A value that unpacks stays, whatever else is odd about it.
func TestAValueThatUnpacksIsReadable(t *testing.T) {
	good := EncodeQCompress([]byte("a song's cues, a song's cues, a song's cues"))
	wrongLength := bytes.Clone(good)
	wrongLength[3]++
	torn := append(bytes.Clone(good[:len(good)/2]), make([]byte, len(good)-len(good)/2)...)
	for name, c := range map[string]struct {
		b    []byte
		want bool
	}{"none": {nil, true}, "empty": {[]byte{0, 0, 0, 0}, true}, "good": {good, true}, "bytes behind it": {append(bytes.Clone(good), 1, 2, 3), true},
		"another length in front": {wrongLength, true}, "torn": {torn, false}, "cut short": {good[:len(good)-3], false}, "zeros": {append([]byte{0, 0, 1, 0}, make([]byte, 60)...), false}} {
		if got := readable(c.b); got != c.want {
			t.Errorf("%s: readable %v, want %v", name, got, c.want)
		}
	}
}

// The comparison can say more than quick_check and not be able to repair it: two rows that a unique index allows once. quick_check
// calls that sound, and the verified copy took no library's place for it. It still does not.
func TestWhatCannotBeRebuiltBringsNoOlderLibrary(t *testing.T) {
	mount, path := checkedLibrary(t, 8)
	r := insert(t, mount)
	PublishMountSnapshot(t.Context(), mount, &r)
	db := openPlain(t, path)
	mustExec(t, db, "UPDATE Track SET comment='set after the copy' WHERE id=2")
	db.Close()
	loseFromIndex(t, path, "index_Track_rating", "rating", 80, 3) // one index that can be made anew
	notUnique(t, path)                                            // and one that cannot
	compared := 0
	beforeIndexCompare = func(context.Context) { compared++ }
	defer func() { beforeIndexCompare = nil }()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	r, err := HealMountDataOnlyContext(ctx, mount, 0)
	if err != nil || !r.Healthy || r.RestoredFromBackup {
		t.Fatalf("healthy %v, the older library took its place %v: %v %v", r.Healthy, r.RestoredFromBackup, err, r.Warnings)
	}
	insert(t, mount)
	if compared != 1 {
		t.Errorf("what cannot be repaired was compared again at the next insertion: %d times", compared)
	}
	if got := said(t, path, "SELECT comment FROM Track WHERE id=2"); got != "set after the copy" {
		t.Fatalf("the comment is %q", got)
	}
}

// What a change that was cut off leaves and integrity_check does not see.
func TestHalvesOfAChangeAreRemoved(t *testing.T) {
	mount, path := checkedLibrary(t, 5)
	db := openPlain(t, path)
	mustExec(t, db, "PRAGMA foreign_keys=OFF")
	mustExec(t, db, "INSERT INTO Playlist(id,title,parentListId,isPersisted,nextListId) VALUES(1,'a',0,1,0)")
	const own = "test-library-uuid"
	mustExec(t, db, "INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(1,1,1,?,2,0)", own)
	mustExec(t, db, "INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(2,1,777,?,3,0)", own) // a song that is not there
	mustExec(t, db, "INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(3,1,888,'another-library',0,0)")
	mustExec(t, db, "INSERT INTO PerformanceData(trackId) VALUES(999)")
	db.Close()
	// Without a sign that a change was cut off, the entry stays as it always has: a library can come like this from elsewhere.
	r := insert(t, mount)
	if r.PlaylistEntityOrphans != 0 || r.PerformanceOrphans != 1 {
		t.Fatalf("no sign of a cut: entries %d, performance rows %d", r.PlaylistEntityOrphans, r.PerformanceOrphans)
	}
	db = openPlain(t, path)
	mustExec(t, db, "PRAGMA foreign_keys=OFF")
	mustExec(t, db, "INSERT INTO PerformanceData(trackId) VALUES(999)")
	db.Close()
	loseFromIndex(t, path, "index_Track_rating", "rating", 80, 3)
	r = insert(t, mount)
	if r.PlaylistEntityOrphans != 1 || r.PerformanceOrphans != 1 {
		t.Fatalf("entries %d, performance rows %d", r.PlaylistEntityOrphans, r.PerformanceOrphans)
	}
	if got := said(t, path, "SELECT group_concat(id||'>'||nextEntityId, ' ') FROM (SELECT * FROM PlaylistEntity ORDER BY id)"); got != "1>3 3>0" {
		t.Fatalf("the playlist: %s", got)
	}
	if got := said(t, path, "SELECT count(*) FROM PerformanceData WHERE trackId NOT IN (SELECT id FROM Track)"); got != "0" {
		t.Fatalf("performance rows without a song: %s", got)
	}
}

// A write torn in two leaves a song whose cues, grid and waveform cannot be unpacked. The verified copy has that song as it was: those
// values come back from it, and nothing else of the older library does.
func TestUnreadableValuesComeBackFromTheVerifiedCopy(t *testing.T) {
	mount, path := checkedLibrary(t, 5)
	r := insert(t, mount)
	PublishMountSnapshot(t.Context(), mount, &r)
	if _, ok := loadSnapshotMeta(mount); !ok {
		t.Fatalf("no verified copy: %+v", r)
	}
	value := func(column string, id int) []byte {
		t.Helper()
		db := openPlain(t, path)
		defer db.Close()
		var b []byte
		if err := db.QueryRow("SELECT "+column+" FROM PerformanceData WHERE trackId=?", id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	cues, beats, wave := value("quickCues", 2), value("beatData", 2), value("overviewWaveFormData", 2)
	db := openPlain(t, path)
	for _, column := range []string{"quickCues", "beatData", "overviewWaveFormData"} {
		b := value(column, 2)
		torn := append(bytes.Clone(b[:len(b)/2]), make([]byte, len(b)-len(b)/2)...)
		mustExec(t, db, "UPDATE PerformanceData SET "+column+"=? WHERE trackId=2", torn)
	}
	mustExec(t, db, "UPDATE Track SET comment='set after the copy' WHERE id=2")
	mustExec(t, db, "UPDATE PerformanceData SET loops=? WHERE trackId=2", rawLoop(100, 200))
	db.Close()
	loops := value("loops", 2)

	r = insert(t, mount)
	if r.ValuesRestored != 3 || r.Waveforms != 1 || r.ReanalysisPending != 0 || r.RestoredFromBackup {
		t.Fatalf("restored %d values, waveforms replaced %d, whole library restored %v", r.ValuesRestored, r.Waveforms, r.RestoredFromBackup)
	}
	for column, want := range map[string][]byte{"quickCues": cues, "beatData": beats, "overviewWaveFormData": wave} {
		if got := value(column, 2); !bytes.Equal(got, want) {
			t.Errorf("%s: %d bytes, not the copy's %d", column, len(got), len(want))
		}
	}
	if got := said(t, path, "SELECT comment FROM Track WHERE id=2"); got != "set after the copy" {
		t.Errorf("the comment is %q: the older library took the place of the newer one", got)
	}
	if got := value("loops", 2); !bytes.Equal(got, loops) {
		t.Errorf("a readable value was replaced by the copy's")
	}
}

func TestUnreadableCueDoesNotResurrectFromOlderSnapshotWhenCleared(t *testing.T) {
	mount, path := checkedLibrary(t, 5)
	value := func() []byte {
		db := openPlain(t, path)
		defer db.Close()
		var b []byte
		if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=2`).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	r := insert(t, mount)
	old := value()
	PublishMountSnapshot(t.Context(), mount, &r)
	db := openPlain(t, path)
	mustExec(t, db, `UPDATE PerformanceData SET quickCues=NULL WHERE trackId=2`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r = insert(t, mount)
	PublishMountSnapshot(t.Context(), mount, &r)
	manifest, ok, err := loadSnapshotManifest(mount)
	if err != nil || !ok || manifest.Current == nil || manifest.Previous == nil {
		t.Fatalf("need current and previous snapshots: %+v", manifest)
	}
	db = openPlain(t, path)
	mustExec(t, db, `UPDATE PerformanceData SET quickCues=? WHERE trackId=2`, []byte{0, 0, 0, 9, 1})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r = insert(t, mount)
	if r.ValuesRestored != 0 {
		t.Fatalf("restored %d values from an older cleared snapshot", r.ValuesRestored)
	}
	if got := value(); bytes.Equal(got, old) {
		t.Fatal("the deleted cues were resurrected from the older snapshot")
	}
}

func TestHistoryDamagedCueDoesNotMaskLiveCueRecovery(t *testing.T) {
	mount, path := checkedLibrary(t, 260)
	r := insert(t, mount)
	PublishMountSnapshot(t.Context(), mount, &r)
	db := openPlain(t, path)
	var original []byte
	if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=2`).Scan(&original); err != nil {
		db.Close()
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE PerformanceData SET quickCues=? WHERE trackId=2`, []byte{0, 0, 0, 9, 1})
	mem := &checked{root: mount, uuid: "test-library-uuid", turn: 1}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	hist := Report{history: true}
	if err := healPerformance(withChecked(t.Context(), mem), tx, &hist); err != nil {
		tx.Rollback()
		db.Close()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		db.Close()
		t.Fatal(err)
	}
	mem.save(true, true)
	if len(mem.known) < checkedLeast {
		db.Close()
		t.Fatalf("history pass did not populate checked cache: %d entries", len(mem.known))
	}
	tx, err = db.Begin()
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	live := Report{}
	copies := &rowCopy{mount: mount}
	if err := healPerformance(withRowCopy(withChecked(t.Context(), mem), copies), tx, &live); err != nil {
		tx.Rollback()
		db.Close()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		db.Close()
		t.Fatal(err)
	}
	copies.close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if live.ValuesRestored != 1 {
		t.Fatalf("history cached unreadable row as clean: restored=%d known=%d", live.ValuesRestored, live.SongsKnown)
	}
	gotDB := openPlain(t, path)
	defer gotDB.Close()
	var got []byte
	if err := gotDB.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=2`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatal("live cue field was not restored from the verified copy")
	}
}

// The mount hook writes the note itself, in C (tools/edisksd-hook: note_ejected_library; its test has the same words for the same
// library): starting a program between Engine's release and the unmount takes a unit about as long as Engine may need to open the
// library again.
func TestTheMountHookWritesTheSameNote(t *testing.T) {
	mount := t.TempDir()
	path := filepath.Join(mount, "Engine Library", "Database2", "m.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	library := make([]byte, 4096)
	copy(library, "SQLite format 3\x00")
	library[26], library[27] = 1, 41
	if err := os.WriteFile(path, library, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Time{}, time.Unix(1764468000, 999000000)); err != nil {
		t.Fatal(err)
	}
	writeNote(mount, inUseHead)
	eject(mount)
	if got, want := readVerified(mount), "EngineX verified 1\nm.db 297 4096 1764468000\n"; got != want {
		t.Fatalf("the note is %q, the hook's %q", got, want)
	}
	source, err := os.ReadFile(filepath.Join("..", "..", "tools", "edisksd-hook", "edisksd_hook.c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`#define NOTE_SIZE 512`, `#define NOTE_IN_USE "EngineX in use 1\n"`, `#define NOTE_EJECTED "EngineX verified 1\nm.db %u %lld %lld\n"`,
		`".enginex-backup/verified"`,
	} {
		if !bytes.Contains(source, []byte(line)) {
			t.Errorf("the hook has no %s", line)
		}
	}
	if noteSize != 512 || inUseHead != "EngineX in use 1\n" || verifiedFile != ".enginex-backup/verified" {
		t.Errorf("the words here are others: %d %q %q", noteSize, inUseHead, verifiedFile)
	}
}
