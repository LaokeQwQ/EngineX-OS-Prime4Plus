package bridge

import (
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// This is a later rekordbox import, not the deck's selection/drop operation.
// An Engine-created list can be explicitly exported too. Even under the same
// folder and title, a new row must not inherit the vanished list's ownership.
func TestReimportDoesNotClaimReplacementPlaylist(t *testing.T) {
	for _, c := range []struct {
		name     string
		onDemand bool
		empty    bool
	}{
		{"populated", false, false},
		{"on-demand", true, false},
		{"empty", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			mount := stick(t)
			o := MountOptions{OnDemand: c.onDemand}
			mountNow(t, mount, o)
			db := p5DB(t, mount)
			parent := p5ListID(t, db, "Nested")
			var old int64
			if err := db.QueryRow(`SELECT id FROM Playlist WHERE parentListId=? AND title='同名'`, parent).Scan(&old); err != nil {
				t.Fatal(err)
			}
			key := ""
			first := snapshot(t, mount)
			for k, l := range first.Lists {
				if l.EngineID == old {
					key = k
				}
			}
			if key == "" {
				t.Fatal("source list absent from first snapshot")
			}
			original := p5Members(t, db, old)
			if _, err := db.Exec(`PRAGMA foreign_keys=ON; DELETE FROM Playlist WHERE id=?`, old); err != nil {
				t.Fatal(err)
			}
			var native []int64
			if !c.empty {
				native = []int64{first.Tracks["music/three.wav"].EngineID}
			}
			replacement := p5NativeList(t, db, "同名", parent, native, true)
			if replacement == old {
				t.Fatal("fixture reused the deleted ID")
			}
			db.Close()
			const members = `SELECT id,listId,trackId,databaseUuid,nextEntityId,membershipReference FROM PlaylistEntity WHERE listId=? ORDER BY id`
			before := query(t, mount, members, replacement)
			ids := trackIDs(t, mount)
			pdb := testfixture.PDB()
			p5Reexport(t, mount, pdb)
			mountNow(t, mount, o)
			db = p5DB(t, mount)
			p5AssertNative(t, db, replacement, parent, "同名", native)
			imported := p5ListID(t, db, "同名 (rekordbox)")
			p5AssertNative(t, db, imported, parent, "同名 (rekordbox)", original)
			fifth := first.Tracks["music/five.wav"].EngineID
			db.Close()

			// The fixture's first playlist-entry row is (order 2, track 2, list 12).
			// A real membership change must still update the new imported ID in place.
			binary.LittleEndian.PutUint32(pdb[6*testfixture.PageSize+40+4:], 5)
			p5Reexport(t, mount, pdb)
			mountNow(t, mount, o)
			db = p5DB(t, mount)
			p5AssertNative(t, db, imported, parent, "同名 (rekordbox)", []int64{original[0], fifth})
			p5AssertNative(t, db, replacement, parent, "同名", native)
			if got := query(t, mount, members, replacement); !reflect.DeepEqual(got, before) {
				t.Fatalf("replacement members changed: %v -> %v", before, got)
			}
			s := snapshot(t, mount)
			if l := s.Lists[key]; l == nil || l.EngineID != imported || len(s.Lists) != len(fixtureTree) {
				t.Fatalf("wrong ownership: %v; want only the imported ID %d for this key", l, imported)
			}
			if !reflect.DeepEqual(trackIDs(t, mount), ids) || len(libraryTree(t, mount)) != len(fixtureTree)+1 {
				t.Fatal("tracks changed or duplicate lists created")
			}
		})
	}
}

// Even a complete loss of imported IDs does not identify a root that has
// its own contents as a rebuilt folder. A subsequent rename would delete it.
func TestReimportProtectsPopulatedReplacementRoot(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	db := p5DB(t, mount)
	if _, err := db.Exec(`DELETE FROM PlaylistEntity; DELETE FROM Playlist WHERE parentListId<>0; DELETE FROM Playlist`); err != nil {
		t.Fatal(err)
	}
	native := []int64{snapshot(t, mount).Tracks["music/three.wav"].EngineID}
	replacement := p5NativeList(t, db, "Folder", 0, native, true)
	p5NativeList(t, db, "Other", 0, nil, true)
	db.Close()
	p5Reexport(t, mount, testfixture.PDB())
	mountNow(t, mount, MountOptions{})
	for _, l := range snapshot(t, mount).Lists {
		if l.EngineID == replacement {
			t.Fatalf("bridge claimed populated root %d as %q", replacement, l.Key)
		}
	}
	p5FolderGone(t, mount, "New Set")
	mountNow(t, mount, MountOptions{})
	p5AssertNative(t, p5DB(t, mount), replacement, 0, "Folder", native)
}

// With only one root playlist, replacing it loses every recorded ID and
// reproduces every title. That is still not a rebuilt folder scaffold.
func TestReimportProtectsEmptyRootPlaylist(t *testing.T) {
	mount := stick(t)
	testfixture.LargeExport(t, mount, 3)
	mountNow(t, mount, MountOptions{})
	db := p5DB(t, mount)
	old := p5ListID(t, db, "Large Set")
	original := p5Members(t, db, old)
	if len(original) != 3 {
		t.Fatal("expected three imported tracks")
	}
	if _, err := db.Exec(`DELETE FROM PlaylistEntity; DELETE FROM Playlist`); err != nil {
		t.Fatal(err)
	}
	replacement := p5NativeList(t, db, "Large Set", 0, nil, true)
	if replacement == old {
		t.Fatal("fixture reused the deleted ID")
	}
	db.Close()

	p5Reexport(t, mount, testfixture.LargePDB(3))
	mountNow(t, mount, MountOptions{})
	db = p5DB(t, mount)
	p5AssertNative(t, db, replacement, 0, "Large Set", nil)
	imported := p5ListID(t, db, "Large Set (rekordbox)")
	p5AssertNative(t, db, imported, 0, "Large Set (rekordbox)", original)
	lists := snapshot(t, mount).Lists
	if len(lists) != 1 {
		t.Fatalf("snapshot has %d lists, want one", len(lists))
	}
	for _, l := range lists {
		if l.EngineID != imported {
			t.Fatalf("claimed playlist %d, want %d", l.EngineID, imported)
		}
	}
}

// Identical root folder names are not enough if the underlying source tree
// changed or a second source could not be read.
func TestReimportRejectsAmbiguousRootScaffold(t *testing.T) {
	for _, tc := range []string{"renamed-child", "unreadable-source"} {
		t.Run(tc, func(t *testing.T) {
			mount := stick(t)
			mountNow(t, mount, MountOptions{})
			db := p5DB(t, mount)
			if _, err := db.Exec(`DELETE FROM PlaylistEntity; DELETE FROM Playlist WHERE parentListId<>0; DELETE FROM Playlist`); err != nil {
				t.Fatal(err)
			}
			replacement := p5NativeList(t, db, "Folder", 0, nil, true)
			p5NativeList(t, db, "Other", 0, nil, true)
			db.Close()
			if tc == "renamed-child" {
				p5Reexport(t, mount, testfixture.PDBNamed([5]string{testfixture.UnicodeName, "two.flac", "three.wav", "four.wav", "five.wav"}, "New Set"))
			} else {
				testfixture.Write(t, mount, "PIONEER/rekordbox/exportLibrary.db", []byte("incomplete"))
			}

			mountNow(t, mount, MountOptions{})
			if children := query(t, mount, "SELECT title FROM Playlist WHERE parentListId=?", replacement); len(children) != 0 {
				t.Fatalf("replacement %d received imported children %v", replacement, children)
			}
			db = p5DB(t, mount)
			imported := p5ListID(t, db, "Folder (rekordbox)")
			p5AssertNative(t, db, p5ListID(t, db, "Nested"), imported, "Nested", nil)
			db.Close()
			p5FolderGone(t, mount, "New Set")
			mountNow(t, mount, MountOptions{})
			p5AssertNative(t, p5DB(t, mount), replacement, 0, "Folder", nil)
		})
	}
}
