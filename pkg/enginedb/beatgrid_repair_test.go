package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func readOnly(t *testing.T, root string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "Engine Library", "Database2", "m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func repairFixture(t *testing.T, locked int, def, adj []testMarker, extra ...string) (root string, blob, cues []byte) {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	defer db.Close()
	blob = makeBeatDataBlob(t, 44100, 441000*30, def, adj, []byte{9, 8, 7})
	cues = makeQuickCuesBlob(t, [8]float64{44100, -1, -1, -1, -1, -1, -1, -1}, 1000, 1000)
	insertAnalyzerTrack(t, db, 1, "../Music/a.flac", "flac", "", locked, nil, nil, blob, cues, nil)
	for _, q := range extra {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return root, blob, cues
}

var stockGrid = []testMarker{{-80000, -4, 644, 0}, {13230000, 640, 0, 0}}

// The repair replaces only the adjusted grid: the default grid, the trailer, cues and the
// lock flag stay as they were, and the first repair leaves a full m.db snapshot.
func TestRepairBeatgridWritesAdjustedGridOnly(t *testing.T) {
	root, blob, cues := repairFixture(t, 0, stockGrid, stockGrid)
	anchors := []GridAnchor{{-60000, -4}, {13250000, 640}}
	backup, err := RepairBeatgrid(context.Background(), root, BeatgridRepair{TrackID: 1, Audited: blob, Anchors: anchors})
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(backup); err != nil || st.Size() == 0 {
		t.Fatalf("backup %s: %v", backup, err)
	}
	db := readOnly(t, root)
	defer db.Close()
	var got, gotCues []byte
	if err := db.QueryRow(`SELECT beatData, quickCues FROM PerformanceData WHERE trackId=1`).Scan(&got, &gotCues); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotCues, cues) {
		t.Fatal("cues changed")
	}
	def, adj := readBeatPositions(t, got)
	if len(def) != 2 || def[0] != -80000 || def[1] != 13230000 || len(adj) != 2 || adj[0] != -60000 || adj[1] != 13250000 {
		t.Fatalf("def %v adj %v", def, adj)
	}
	raw, _ := QUncompress(got, 1<<20)
	if !bytes.HasSuffix(raw, []byte{9, 8, 7}) {
		t.Fatal("trailer lost")
	}
	d, a, ok := beatGrids(raw)
	if !ok || bytes.Equal(d, a) {
		t.Fatal("grids not distinct after repair")
	}
}

func TestRepairBeatgridRefusals(t *testing.T) {
	anchors := []GridAnchor{{-60000, -4}, {13250000, 640}}
	edited := []testMarker{{-70000, -4, 644, 0}, {13240000, 640, 0, 0}}
	for _, c := range []struct {
		name     string
		locked   int
		adj      []testMarker
		audited  func([]byte) []byte
		anchors  []GridAnchor
		want     error
		wantText string
		extra    string
	}{
		{name: "rekordbox import", adj: stockGrid, extra: `UPDATE Track SET pdbImportKey=7 WHERE id=1`, want: ErrGridImported},
		{name: "bridge-owned", adj: stockGrid, extra: `UPDATE PerformanceData SET thirdPartySourceId=3 WHERE trackId=1`, want: ErrGridImported},
		{name: "locked", locked: 1, adj: stockGrid, want: ErrGridLocked},
		{name: "edited on deck", adj: edited, want: ErrGridEdited},
		{name: "changed since audit", adj: stockGrid, audited: func(b []byte) []byte { return append([]byte{}, b[:len(b)-1]...) }, want: ErrGridChanged},
		{name: "non-increasing anchors", adj: stockGrid, anchors: []GridAnchor{{10, 0}, {5, 4}}, wantText: "not increasing"},
	} {
		var extra []string
		if c.extra != "" {
			extra = append(extra, c.extra)
		}
		root, blob, _ := repairFixture(t, c.locked, stockGrid, c.adj, extra...)
		audited := blob
		if c.audited != nil {
			audited = c.audited(blob)
		}
		an := anchors
		if c.anchors != nil {
			an = c.anchors
		}
		_, err := RepairBeatgrid(context.Background(), root, BeatgridRepair{TrackID: 1, Audited: audited, Anchors: an})
		if c.want != nil && !errors.Is(err, c.want) || c.wantText != "" && (err == nil || !bytes.Contains([]byte(err.Error()), []byte(c.wantText))) {
			t.Errorf("%s: err %v", c.name, err)
		}
		db := readOnly(t, root)
		var got []byte
		_ = db.QueryRow(`SELECT beatData FROM PerformanceData WHERE trackId=1`).Scan(&got)
		db.Close()
		if !bytes.Equal(got, blob) {
			t.Errorf("%s: row changed", c.name)
		}
	}
}

// A repair queued while Engine had the drive open is applied by the next mount's ApplyPending; one whose
// row changed meanwhile (or with bad anchors) is dropped without blocking other queued edits.
func TestQueuedBeatgridRepairAppliesAtMount(t *testing.T) {
	root, blob, _ := repairFixture(t, 0, stockGrid, stockGrid)
	good := []GridAnchor{{-60000, -4}, {13250000, 640}}
	if err := QueueBeatgridRepair(context.Background(), root, blob, 1, good); err != nil {
		t.Fatal(err)
	}
	if err := QueueBeatgridRepair(context.Background(), root, []byte("other"), 2, good); err != nil { // stale: no such grid
		t.Fatal(err)
	}
	if err := QueueBeatgridRepair(context.Background(), root, blob, 3, []GridAnchor{{5, 1}, {4, 2}}); err != nil {
		t.Fatal(err)
	}
	n, err := ApplyPending(context.Background(), root)
	if err != nil || n != 1 {
		t.Fatalf("applied %d, err %v", n, err)
	}
	db := readOnly(t, root)
	defer db.Close()
	var got []byte
	if err := db.QueryRow(`SELECT beatData FROM PerformanceData WHERE trackId=1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if _, adj := readBeatPositions(t, got); len(adj) != 2 || adj[0] != -60000 {
		t.Fatalf("adjusted %v", adj)
	}
	if _, err := os.Stat(pendingPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue not cleared: %v", err)
	}
}
