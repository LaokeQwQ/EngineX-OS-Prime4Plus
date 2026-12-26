package analyzer

import (
	"context"
	"reflect"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestPlaylistTracksFollowEntityChain(t *testing.T) {
	mdb, _, db := testlibrary.Create(t)
	lib, err := OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	_, err = db.Exec(`INSERT INTO Playlist(id,title) VALUES(1,'Reordered');
INSERT INTO Track(id,path) VALUES(31,'../Opening.wav'),(32,'../Second.wav');
INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId) VALUES
 (40,1,31,'test-library-uuid',50), (50,1,999,'other-drive',55),
 (55,1,888,'test-library-uuid',10), (10,1,32,'test-library-uuid',15),
 (15,1,31,NULL,0);`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := lib.PlaylistTracksByID(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// ID order would give Second, Opening, and deleting the unresolved links before
	// walking the chain makes Second look like a head.
	var paths []string
	for _, track := range got {
		if track.File != "" {
			paths = append(paths, track.EnginePath)
		}
	}
	if want := []string{"../Opening.wav", "../Second.wav"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("playable order=%v; want %v", paths, want)
	}
	wantIDs := []int64{31, 999, 888, 32}
	var ids []int64
	for _, track := range got {
		ids = append(ids, track.ID)
	}
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Fatalf("ordered memberships=%v; want %v", ids, wantIDs)
	}
}

func TestPlaylistTracksDamagedChainTerminatesDeterministically(t *testing.T) {
	mdb, _, db := testlibrary.Create(t)
	lib, err := OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	_, err = db.Exec(`INSERT INTO Playlist(id,title) VALUES(1,'Damaged');
INSERT INTO Track(id,path) VALUES(1,'../A.wav'),(2,'../B.wav'),(3,'../C.wav'),(4,'../D.wav'),(5,'../E.wav');
INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId) VALUES
 (1,1,1,'test-library-uuid',3), (2,1,2,'test-library-uuid',77), (3,1,3,'test-library-uuid',1),
 (4,1,4,'test-library-uuid',2), (5,1,5,'test-library-uuid',2);`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := lib.PlaylistTracksByID(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, track := range got {
		ids = append(ids, track.ID)
	}
	if want := []int64{4, 2, 5, 1, 3}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ordered memberships=%v; want %v", ids, want)
	}
}
