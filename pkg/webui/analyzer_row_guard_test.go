package webui

import (
	"fmt"
	"path/filepath"
	"testing"
)

// Engine 5.4.0 inserts every row it adds itself (a track loaded or added on the deck) with
// pdbImportKey=0, not NULL; only a rekordbox-converted row has a positive key. The analyzer socket
// must serve the first kinds of row and refuse the second, and the hook sends track_id=0 and a path.
// (Found in the real-Engine sandbox: the guard was "pdbImportKey IS NOT NULL", so a real deck's own
// rows all got a 409 and every first load fell back to stock.)
func TestAnalyzerSocketServesRowsEngineAddedWithZeroPdbImportKey(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "engine-added.wav")
	writeBarredWAV(t, file, 12)
	lib := filepath.Join(h.root, "Engine Library")
	if _, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey)
		VALUES('../Music/engine-added.wav','engine-added.wav','x',0,1,0,0)`); err != nil {
		t.Fatal(err)
	}
	hookRequest := map[string]any{"library": lib, "track_id": 0, "path": file, "sample_rate": 0, "format": "", "source": "engine-load", "timeout_ms": 0}
	for _, c := range []struct {
		name string
		key  string
		want int
	}{
		{"engine-added row (pdbImportKey=0)", "0", 200},
		{"row from an older schema (pdbImportKey NULL)", "NULL", 200},
		{"rekordbox-converted row (pdbImportKey>0)", "7", 409},
	} {
		if _, err := h.db.Exec(fmt.Sprintf(`UPDATE Track SET isAnalyzed=0,pdbImportKey=%s WHERE path='../Music/engine-added.wav'`, c.key)); err != nil {
			t.Fatal(err)
		}
		if code, body := h.post(hookRequest); code != c.want {
			t.Errorf("%s: status %d, want %d (%.80s)", c.name, code, c.want, body)
		}
	}
}
