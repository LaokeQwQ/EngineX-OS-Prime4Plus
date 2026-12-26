package analyzer

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestPlaylistTracksSourceIdentity(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	_, err = db.Exec(`
INSERT INTO Playlist(id,title) VALUES(1,'Friday');
INSERT INTO Track(id,path,isAnalyzed) VALUES
 (20,'../Unrelated.wav',1), (21,'../Local.wav',0), (22,'../Legacy.wav',0), (23,'../Old.wav',1);
INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId) VALUES
 (1,1,20,'other-drive',2), (2,1,404,'other-drive',3), (3,1,21,'other-drive',4),
 (4,1,21,'test-library-uuid',5), (5,1,22,NULL,6), (6,1,23,'',7),
 (7,1,505,'test-library-uuid',8), (8,1,606,NULL,0);`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := lib.PlaylistTracks(context.Background(), "Friday")
	if err != nil {
		t.Fatal(err)
	}
	// The foreign member must never inherit the path or the analyzed flag from local #20.
	// The foreign #21 does not suppress the explicitly local #21 later in the playlist.
	want := []PlaylistTrack{
		{ID: 20}, {ID: 404}, {ID: 21},
		{ID: 21, EnginePath: "../Local.wav", File: filepath.Join(root, "Local.wav")},
		{ID: 22, EnginePath: "../Legacy.wav", File: filepath.Join(root, "Legacy.wav")},
		{ID: 23, EnginePath: "../Old.wav", File: filepath.Join(root, "Old.wav"), Analyzed: true},
		{ID: 505}, {ID: 606},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d members: %+v; want %d including unresolved sources", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("member %d = %+v; want %+v", i, got[i], want[i])
		}
	}
}
