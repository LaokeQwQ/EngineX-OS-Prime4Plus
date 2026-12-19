package webui

import (
	"path/filepath"
	"testing"
)

// Exercise the HTTP queue, status endpoint and actual Engine library. A false match is a
// write to an unrelated local track, not just a wrong filename in a listing.
func TestPlaylistAnalyzeForeignIDsDoNotWriteLocalTrack(t *testing.T) {
	h := newAnalyzerHarness(t)
	writeBarredWAV(t, filepath.Join(h.root, "Unrelated.wav"), 12)
	_, err := h.db.Exec(`INSERT INTO Track(id,path,filename,fileType,isAnalyzed) VALUES
 (20,'../Unrelated.wav','Unrelated.wav','wav',0);
INSERT INTO Playlist(id,title) VALUES (1,'Foreign set');
INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId) VALUES
 (10,1,20,'other-drive',11), (11,1,404,'other-drive',0);`)
	if err != nil {
		t.Fatal(err)
	}
	before := h.rowDigest("../Unrelated.wav")
	st := h.run(map[string]any{"path": h.root, "playlist_id": 1})
	var analyzed bool
	if err := h.db.QueryRow("SELECT isAnalyzed FROM Track WHERE id=20").Scan(&analyzed); err != nil {
		t.Fatal(err)
	}
	unchanged := before == h.rowDigest("../Unrelated.wav")
	t.Logf("state=%s total=%d completed=%d analyzed=%d unreachable=%d unrelated.isAnalyzed=%t row_digest_unchanged=%t", st.State, st.Total, st.Completed, st.Analyzed, st.Unreachable, analyzed, unchanged)
	if st.State != "done" || st.Total != 0 || st.Completed != 0 || st.Analyzed != 0 || st.Unreachable != 2 || st.Note == "" || analyzed || !unchanged {
		t.Errorf("job=%+v; want both foreign members skipped and local #20 untouched", st)
	}
}
