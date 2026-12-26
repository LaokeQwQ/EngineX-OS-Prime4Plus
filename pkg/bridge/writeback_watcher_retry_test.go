package bridge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestPartialWriteSchedulesWatcherAndSurvivesReattach(t *testing.T) {
	ctx := context.Background()
	mount, _ := issue381Stick(t, 2, true, time.Unix(1700000100, 0))
	mountNow(t, mount, MountOptions{Full: true, Publish: true})
	issue381StageTracks(t, mount, 1, 2)
	mountNow(t, mount, MountOptions{Full: true, Publish: true})
	t.Cleanup(SetCueRunDirForTest(t.TempDir()))
	// Prove that an otherwise settled stick (not a new import) is woken.
	if _, err := WriteBackCues(ctx, mount, WriteBackOptions{}); err != nil {
		t.Fatal(err)
	}
	if needsInitialSettle(mount) {
		t.Fatal("fixture never settled")
	}
	s := snapshot(t, mount)
	tr := trackOf(t, s, issue381TrackRel(1))
	var deviceID, oneID uint32
	for _, r := range tr.Refs {
		if r.Kind == rbstate.DeviceLibrary {
			deviceID = r.ID
		}
		if r.Kind == rbstate.OneLibrary {
			oneID = r.ID
		}
	}
	if deviceID == 0 || oneID == 0 {
		t.Fatalf("expected dual export: %+v", tr.Refs)
	}
	db := openStickDB(t, mount)
	if _, err := db.Exec("UPDATE Track SET comment='Partial update' WHERE id=?", tr.EngineID); err != nil {
		t.Fatal(err)
	}
	// The Track metadata trigger sets lastEditTime at second granularity.
	if _, err := db.Exec("UPDATE Track SET lastEditTime=COALESCE(lastEditTime,0)+7 WHERE id=?", tr.EngineID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wal := path + "-wal"
	if err := os.WriteFile(wal, []byte("temporarily busy"), 0600); err != nil {
		t.Fatal(err)
	}
	w := NewCueWatcher("")
	w.ejectDir = t.TempDir()
	st := &cueStick{}
	var first WriteBackResult
	w.pass = func(ctx context.Context, mount string, opts WriteBackOptions) (WriteBackResult, error) {
		first, err = WriteBackCues(ctx, mount, opts)
		return first, err
	}
	w.run(ctx, mount, st, make(chan struct{}))
	if err != nil || first.FilesUpdated != 1 || first.OneLibraryUpdated {
		t.Fatalf("partial: %+v %v", first, err)
	}
	d, err := rekordbox.ReadPDBTracksByID(filepath.Join(mount, "PIONEER", "rekordbox", "export.pdb"), map[uint32]bool{deviceID: true})
	if err != nil || len(d.Tracks) != 1 || d.Tracks[0].Comment != "Partial update" {
		t.Fatalf("DeviceLibrary: %+v %v", d, err)
	}
	partial := trackOf(t, snapshot(t, mount), issue381TrackRel(1))
	if partial.Edit != tr.Edit {
		t.Errorf("partial write advanced snapshot timestamp: %d -> %d", tr.Edit, partial.Edit)
	}
	if st.due.IsZero() {
		t.Error("watcher did not schedule a retry; no further m.db edit will arrive")
	}
	if !needsInitialSettle(mount) {
		t.Error("reattached watcher would not prioritize the persisted retry")
	}
	snapPath := filepath.Join(dbDir(mount), rbstate.SnapshotName)
	beforeRetry, ok := statIdent(snapPath)
	if !ok {
		t.Fatal("snapshot missing")
	}
	retry, err := WriteBackCues(ctx, mount, WriteBackOptions{Session: &st.session})
	if err != nil || retry.FilesUpdated != 0 {
		t.Fatalf("busy retry redundantly wrote export: %+v %v", retry, err)
	}
	if after, ok := statIdent(snapPath); !ok || beforeRetry != after {
		t.Error("busy pass replaced an unchanged snapshot")
	}
	if got := trackOf(t, snapshot(t, mount), issue381TrackRel(1)).WriteBackPending; got != 1<<rbstate.OneLibrary {
		t.Fatalf("pending sources after repeated busy read: %d", got)
	}
	if err := os.Remove(wal); err != nil {
		t.Fatal(err)
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, before) {
		t.Fatalf("unavailable OneLibrary was touched: %v", err)
	}
	// Both refs now resolve, but the already staged, encrypted OneLibrary
	// cannot be published. No snapshot acknowledgement may escape. The
	// watcher must stay scheduled without another deck edit.
	injected := errors.New("temporary pre-publication failure")
	st.due = time.Time{}
	w.pass = func(ctx context.Context, mount string, opts WriteBackOptions) (WriteBackResult, error) {
		opts.BeforeRename = func(dst string) error {
			if dst == path {
				return injected
			}
			return nil
		}
		first, err = WriteBackCues(ctx, mount, opts)
		return first, err
	}
	w.run(ctx, mount, st, make(chan struct{}))
	if !errors.Is(err, injected) || first.FilesUpdated != 0 || st.due.IsZero() {
		t.Fatalf("pre-publication failure lost the retry: result=%+v err=%v due=%v", first, err, st.due)
	}
	if after, ok := statIdent(snapPath); !ok || beforeRetry != after {
		t.Fatal("failed publication acknowledged snapshot")
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, before) {
		t.Fatalf("failed publication changed OneLibrary: %v", err)
	}
	next, err := WriteBackCues(ctx, mount, WriteBackOptions{})
	if err != nil || next.FilesUpdated != 1 || !next.OneLibraryUpdated {
		t.Fatalf("retry without another edit: %+v %v", next, err)
	}
	prepared, _, err := rekordbox.PrepareOneLibrary(ctx, path, newKeyCache())
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	one, err := prepared.ReadTracksByID(ctx, map[uint32]bool{oneID: true})
	if err != nil || len(one.Tracks) != 1 || one.Tracks[0].Comment != "Partial update" {
		t.Fatalf("OneLibrary after retry: %+v %v", one, err)
	}
	if needsInitialSettle(mount) {
		t.Fatal("watcher still requests retry after all sources succeeded")
	}
	final, err := WriteBackCues(ctx, mount, WriteBackOptions{})
	if err != nil || final.FilesUpdated != 0 {
		t.Fatalf("third pass not settled: %+v %v", final, err)
	}
}

// A desktop replacement is not a transient WAL: the ID/path/hash guard must
// remain closed even if a sibling matches, and an idle deck must not spin.
func TestPartialWriteConflictDoesNotScheduleAnIdleRetry(t *testing.T) {
	const path = "Contents/owned.wav"
	row := dbCandidate{key: rbstate.FoldPath(path), track: &rbstate.Track{
		Key: rbstate.FoldPath(path), Refs: []rbstate.SourceRef{
			{Kind: rbstate.DeviceLibrary, ID: 1}, {Kind: rbstate.OneLibrary, ID: 2, RecordHash: "imported"},
		},
	}}
	libs := map[rbstate.LibraryKind]SourceLibrary{
		rbstate.DeviceLibrary: {Lib: &rekordbox.Library{Tracks: []rekordbox.Track{{ID: 1, Path: path}}}},
		rbstate.OneLibrary:    {Lib: &rekordbox.Library{Tracks: []rekordbox.Track{{ID: 2, Path: path, RecordHash: "different", Comment: "desktop edit"}}}},
	}
	retry := make(map[string]uint8)
	changes, matched, err := buildChanges(context.Background(), nil, libs, []dbCandidate{row}, retry)
	if err != nil || len(changes) != 0 || matched[row.key] || retry[row.key] != 0 {
		t.Fatalf("protected identity mismatch must not be written, acknowledged or retried on a timer: changes=%v matched=%v retry=%v err=%v", changes, matched, retry, err)
	}
}
