package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A PRIME 4 / PRIME 4+ channel's LINE switch unloads its deck (stock). The pack loads the
// same file back when the switch returns, and asks GET /v1/enginex/line-keep which file
// Engine's TrackNetworkPath names. The answer must be the deck's own file or nothing.
func TestLineKeepNamesTheDecksFile(t *testing.T) {
	data, media := t.TempDir(), t.TempDir()
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	write := func(f string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("RIFF....WAVE"), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	stick := write(filepath.Join(media, "STICK", "Music", "Artist - Title.wav"))
	internal := write(filepath.Join(data, "music", "fxled-a.wav"))
	write(filepath.Join(media, "A", "Shared", "same.mp3"))
	write(filepath.Join(media, "B", "Shared", "same.mp3"))
	write(filepath.Join(data, "inMusicTempFiles", "123_cached.wav"))
	write(filepath.Join(media, "STICK", "notes.txt"))

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: media}, nil)
	defer s.Close()
	ask := func(net, remote string) (int, lineKeepAnswer) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/enginex/line-keep?net="+url.QueryEscape(net), nil)
		req.RemoteAddr = remote
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var a lineKeepAnswer
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
				t.Fatalf("%s: %v %s", net, err, w.Body.String())
			}
		}
		return w.Code, a
	}
	const unit = "net://849032fe-0000-4000-8000-000000000001/"
	for _, c := range []struct {
		name, net, want string
	}{
		{"mount name", unit + "STICK/Music/Artist - Title.wav", stick},
		{"volume identifier", unit + "c54d975471d04323/Music/Artist - Title.wav", stick},
		{"URL-escaped", unit + "STICK/Music/Artist%20-%20Title.wav", stick},
		{"internal /data", unit + "c54d975471d04323/music/fxled-a.wav", internal},
		{"(Unknown) is /data", unit + "(Unknown)/music/fxled-a.wav", internal},
	} {
		code, a := ask(c.net, "127.0.0.1:40000")
		if code != http.StatusOK || a.Path != c.want || a.Key == "" {
			t.Errorf("%s: got %d %+v, want %s", c.name, code, a, c.want)
		}
	}
	for _, c := range []struct{ name, net string }{
		{"two drives hold the path", unit + "c54d975471d04323/Shared/same.mp3"},
		{"Engine's cached copy", unit + "(Unknown)/inMusicTempFiles/123_cached.wav"},
		{"not audio", unit + "STICK/notes.txt"},
		{"outside the drive", unit + "STICK/../../../etc/passwd.wav"},
		{"volume escapes", unit + "../Music/Artist - Title.wav"},
		{"missing file", unit + "STICK/Music/gone.wav"},
		{"no path", unit + "STICK"},
	} {
		if code, a := ask(c.net, "127.0.0.1:40000"); code != http.StatusNotFound && code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d %+v, want no file", c.name, code, a)
		}
	}
	if code, _ := ask("streaming://tidal/123", "127.0.0.1:40000"); code != http.StatusUnprocessableEntity {
		t.Errorf("streamed track: got %d, want 422", code)
	}
	if code, _ := ask(unit+"STICK/Music/Artist - Title.wav", "192.168.1.20:40000"); code != http.StatusForbidden {
		t.Errorf("from the network: got %d, want 403", code)
	}

	// The same name, rewritten: another key, so the pack does not load a different file as the deck's track.
	_, before := ask(unit+"STICK/Music/Artist - Title.wav", "127.0.0.1:40000")
	later := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(stick, []byte("RIFF........WAVE"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(stick, later, later)
	if _, after := ask(unit+"STICK/Music/Artist - Title.wav", "127.0.0.1:40000"); after.Path != before.Path || after.Key == before.Key {
		t.Errorf("rewritten file: before %+v after %+v, want the same path with another key", before, after)
	}

	// The drive is pulled while the channel is on LINE: no file, the deck stays empty.
	if err := os.RemoveAll(filepath.Join(media, "STICK")); err != nil {
		t.Fatal(err)
	}
	if code, a := ask(unit+"STICK/Music/Artist - Title.wav", "127.0.0.1:40000"); code != http.StatusNotFound {
		t.Errorf("removed drive: got %d %+v, want 404", code, a)
	}
}
