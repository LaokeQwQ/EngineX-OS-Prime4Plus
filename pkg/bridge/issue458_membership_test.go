package bridge

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

func TestIssue458SameSourceIDDoesNotRetargetNativeSet(t *testing.T) {
	m := stick(t)
	mountNow(t, m, MountOptions{})
	id := snapshot(t, m).Tracks["music/two.flac"].EngineID
	db := p5DB(t, m)
	list := p5NativeList(t, db, "Original", 0, []int64{id}, false)
	db.Close()
	const q = "SELECT t.id,t.path FROM Track t JOIN PlaylistEntity e ON t.id=e.trackId WHERE e.listId=?"
	before := query(t, m, q, list)
	testfixture.Write(t, m, "MUSIC/different.wav", testfixture.WAV(false))
	p5Reexport(t, m, testfixture.PDBNamed([5]string{testfixture.UnicodeName, "different.wav", "three.wav", "four.wav", "five.wav"}, "New set"))
	mountNow(t, m, MountOptions{})
	if got := query(t, m, q, list); len(before) != 1 || !reflect.DeepEqual(got, before) {
		t.Fatalf("changed the native selection: %v -> %v", before, got)
	}
	if nt := snapshot(t, m).Tracks["music/different.wav"]; nt == nil || nt.EngineID == 0 || nt.EngineID == id {
		t.Fatal("the new export track needs its own Engine row")
	}
}

// An export can stop referring to a file that a DJ added to an Engine
// playlist. Compare the actual links, including order and file identity.
func TestIssue458SharedTracksSurviveRefresh(t *testing.T) {
	for _, scenario := range []string{"smaller export", "missing files"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
			m := filepath.Join(base, "drive")
			testfixture.LargeExport(t, m, 20)
			mountNow(t, m, MountOptions{})
			stageAll(t, m)
			mountNow(t, m, MountOptions{Publish: true})
			db := p5DB(t, m)
			ids := make(map[int]int64)
			for _, n := range []int{1, 17, 18, 19, 20} {
				var id int64
				if err := db.QueryRow("SELECT id FROM Track WHERE path=?", "../"+testfixture.LargeTrackPath(n)).Scan(&id); err != nil {
					t.Fatal(err)
				}
				ids[n] = id
			}
			list := p5NativeList(t, db, "Deck Set", 0, []int64{ids[18], ids[1], ids[17]}, true)
			if _, err := db.Exec("UPDATE PlaylistEntity SET nextEntityId=id+1 WHERE listId=? AND trackId<>?", list, ids[17]); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO PreparelistEntity(trackId,trackNumber) VALUES(?,1)", ids[19]); err != nil {
				t.Fatal(err)
			}
			db.Close()
			const members = "SELECT e.id,e.trackId,e.databaseUuid,e.nextEntityId,t.path FROM PlaylistEntity e LEFT JOIN Track t ON t.id=e.trackId WHERE listId=? ORDER BY e.id"
			want := query(t, m, members, list)
			if scenario == "smaller export" {
				p5Reexport(t, m, testfixture.LargePDB(16))
			} else {
				for n := 17; n <= 20; n++ {
					if err := os.Remove(filepath.Join(m, testfixture.LargeTrackPath(n))); err != nil {
						t.Fatal(err)
					}
				}
				p5Reexport(t, m, testfixture.LargePDB(20))
				if _, err := FillInBackground(context.Background(), m, FillOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				mountNow(t, m, MountOptions{Publish: true})
				if got := query(t, m, members, list); !reflect.DeepEqual(got, want) {
					t.Fatalf("membership changed: %v, want %v", got, want)
				}
				if len(query(t, m, "SELECT t.path FROM Track t JOIN PreparelistEntity p ON p.trackId=t.id WHERE t.id=?", ids[19])) != 1 {
					t.Fatal("Prepare lost a track")
				}
				if len(query(t, m, "SELECT id FROM Track WHERE id=?", ids[20])) != 0 {
					t.Fatal("unreferenced bridge track was not retired")
				}
			}
		})
	}
}
