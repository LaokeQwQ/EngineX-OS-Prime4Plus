package webui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A playlist that is only blanks is a mistake, not a request for a folder job: after trimming it used to
// read as "no playlist", and the request analyzed the whole path as a folder.
func TestPlaylistAnalyzeBlankPlaylistIsABadRequest(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.importTrack("Set/a.wav", "Alpha")
	if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0`); err != nil {
		t.Fatal(err)
	}
	post := func(body map[string]any) int {
		t.Helper()
		b, _ := json.Marshal(body)
		resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, blank := range []string{"   ", "\t", " \n "} {
		if code := post(map[string]any{"path": h.root, "playlist": blank}); code != http.StatusBadRequest {
			t.Errorf("playlist %q: %d, want 400", blank, code)
		}
		if code := post(map[string]any{"path": h.root, "playlist": blank, "playlist_id": 1}); code != http.StatusBadRequest {
			t.Errorf("playlist %q with playlist_id: %d, want 400", blank, code)
		}
	}
	// Nothing was queued, the track is still unanalyzed, and a real folder request still works.
	var analyzed int
	h.db.QueryRow(`SELECT COALESCE(isAnalyzed,0) FROM Track`).Scan(&analyzed)
	if analyzed != 0 {
		t.Fatalf("a refused request analyzed a track")
	}
	if st := h.run(map[string]any{"path": h.root + "/Set"}); st.State != "done" || st.Analyzed != 1 {
		t.Fatalf("folder job after the refusals: %+v", st)
	}
}
