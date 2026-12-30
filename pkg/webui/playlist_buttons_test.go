package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// #601: the Playlist Bank buttons A B C on the screen of the library show only with
// playlist_buttons=1. The key is absent unless the switch is on, and the deck and the
// Web Console change it with the same /v1/enginex/ui call.
func TestPlaylistButtonsKeyAbsentIsOff(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	if s.loadUI().PlaylistButtons {
		t.Fatal("no settings.conf: playlistButtons on, want off")
	}
	// Another setting saved: the key of the buttons is still not written.
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "tapWaveformToPreview=1"); code != http.StatusOK {
		t.Fatalf("tapWaveformToPreview: HTTP %d", code)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(conf), "playlist_buttons") {
		t.Fatalf("settings.conf writes playlist_buttons while it is off:\n%s", conf)
	}
	// Go reads on only for "1" or "true" in any case, as the deck's settings.conf reader does.
	for val, want := range map[string]bool{"1": true, "true": true, "TRUE": true, "0": false, "false": false, "yes": false, "": false} {
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("playlist_buttons="+val+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := s.loadUI().PlaylistButtons; got != want {
			t.Errorf("playlist_buttons=%q: on=%v, want %v", val, got, want)
		}
	}
}

func TestPlaylistButtonsWebConsoleRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	state := func() (bool, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		conf, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		on, ok := got["playlistButtons"].(bool)
		if !ok {
			t.Fatal("GET /v1/enginex/ui has no playlistButtons")
		}
		return on, string(conf)
	}
	if on, _ := state(); on {
		t.Fatal("default: on, want off")
	}
	if code, v := uiPost(t, srv.URL, "playlistButtons=1"); code != http.StatusOK || !v.PlaylistButtons {
		t.Fatalf("on: HTTP %d playlistButtons=%v", code, v.PlaylistButtons)
	}
	if on, conf := state(); !on || !strings.Contains(conf, "playlist_buttons=1\n") {
		t.Fatalf("on: GET=%v settings.conf=%q", on, conf)
	}
	if code, v := uiPost(t, srv.URL, "playlistButtons=0"); code != http.StatusOK || v.PlaylistButtons {
		t.Fatalf("off: HTTP %d playlistButtons=%v", code, v.PlaylistButtons)
	}
	if on, conf := state(); on || strings.Contains(conf, "playlist_buttons") {
		t.Fatalf("off: GET=%v settings.conf=%q", on, conf)
	}
	// The settings.conf name is accepted too, like the other two-state rows.
	if code, v := uiPost(t, srv.URL, "playlist_buttons=true"); code != http.StatusOK || !v.PlaylistButtons {
		t.Fatalf("legacy name: HTTP %d playlistButtons=%v", code, v.PlaylistButtons)
	}
	if code, _ := uiPost(t, srv.URL, "playlistButtons=maybe"); code != http.StatusBadRequest {
		t.Fatalf("invalid: HTTP %d, want 400", code)
	}
	if on, _ := state(); !on {
		t.Fatal("a refused value changed the setting")
	}
}

func TestPlaylistButtonsCopyAndWebConsoleRow(t *testing.T) {
	payload := copyUIExport(uiSettings{PlaylistButtons: true})
	if string(payload["playlistButtons"]) != "true" {
		t.Fatalf("settings copy omits playlistButtons: %s", payload["playlistButtons"])
	}
	only := map[string]json.RawMessage{"playlistButtons": payload["playlistButtons"]}
	// PRIME 4 G2 and SYSTEM ONE have the buttons themselves.
	for board, copied := range map[string]bool{"SC5000": true, "PRIME4": true, "SCLIVE4": true, "MIXSTREAMPRO": true, "PRIME4G2": false, "SYSTEMONE": false} {
		got, skipped, err := copyUIMerge(uiSettings{}, only, board)
		if err != nil {
			t.Fatalf("%s: %v", board, err)
		}
		if got.PlaylistButtons != copied || slices.Contains(skipped, "playlistButtons") == copied {
			t.Errorf("%s: playlistButtons=%v skipped=%v, want copied=%v", board, got.PlaylistButtons, skipped, copied)
		}
	}
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-toggle="playlistButtons"`,
		"Playlist Buttons (A B C)", "歌单按钮（A B C）", "歌單按鈕（A B C）", "Botones de listas (A B C)",
		// Hidden where the deck hides its row.
		"tg('playlistButtons').closest('.setting').hidden=v.board==='PRIME4G2'||v.board==='SYSTEMONE';",
	} {
		if !strings.Contains(string(html), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	// On the page "Drives and library", beside the other library settings.
	if i, j := strings.Index(string(html), `data-pg="drives"`), strings.Index(string(html), `data-toggle="playlistButtons"`); i < 0 || j < i || strings.Index(string(html), `data-pg="share"`) < j {
		t.Errorf("the playlistButtons row is not on the Drives and library page")
	}
}
