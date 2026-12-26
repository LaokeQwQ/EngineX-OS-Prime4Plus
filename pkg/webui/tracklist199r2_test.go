package webui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

func recorderTestServer(t *testing.T, mediaRoot string) *Server {
	t.Helper()
	setBoardForTest(t, "inmusic,jc11")
	s := New(Config{AccessToken: "tok", StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: mediaRoot}, nil)
	t.Cleanup(func() { s.Close() })
	s.RegisterBroadcastRoutes()
	return s
}

func recorderPost(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func writeWAV(t *testing.T, path string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, append([]byte("RIFF"), make([]byte, 96)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

// #199 r2: a stock-recorder set's sidecars go next to the WAV recorded during the set,
// the CUE names that WAV, and another drive's Sessions/ folder is left unchanged.
func TestStockRecorderSidecarsOnlyBesideItsOwnWAV(t *testing.T) {
	media := t.TempDir()
	sessA := filepath.Join(media, "USB A", "Sessions")
	sessB := filepath.Join(media, "USB B", "Sessions")
	for _, d := range []string{sessA, sessB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeWAV(t, filepath.Join(sessB, "Old Set.wav"), time.Now().Add(-48*time.Hour))

	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1")
	recorderPost(t, s, "/api/broadcast/metadata?artist=Overmono&title=So+U+Kno&deck=1")
	wav := filepath.Join(sessA, "Recording 1.wav")
	writeWAV(t, wav, time.Now().Add(-2*time.Second))
	// B also gets a newer, unrelated WAV inside the set's window.
	writeWAV(t, filepath.Join(sessB, "Unrelated.wav"), time.Now())
	beforeB := listDir(t, sessB)
	recorderPost(t, s, "/api/tracklist?recorderActive=0&audioFile="+url.QueryEscape(wav))

	if got := listDir(t, sessB); !slices.Equal(got, beforeB) {
		t.Fatalf("other drive's Sessions changed: before %v after %v", beforeB, got)
	}
	base := strings.TrimSuffix(wav, ".wav")
	for _, ext := range []string{".txt", ".cue", ".mixcloud.txt", ".json"} {
		if _, err := os.Stat(base + ext); err != nil {
			t.Fatalf("missing %s next to the recording: %v (have %v)", ext, err, listDir(t, sessA))
		}
	}
	cue, _ := os.ReadFile(base + ".cue")
	if !strings.Contains(string(cue), `FILE "Recording 1.wav" WAVE`) || !strings.Contains(string(cue), "So U Kno") {
		t.Fatalf("CUE must name the recorded WAV:\n%s", cue)
	}
	if n := len(listDir(t, sessA)); n != 5 {
		t.Fatalf("expected WAV + 4 sidecars on drive A, got %v", listDir(t, sessA))
	}

	// The console download of the same set names the same WAV.
	sess, ok := s.TracklistManager().Latest()
	if !ok || sess.AudioFile != "Recording 1.wav" {
		t.Fatalf("saved set should record its WAV, got %+v", sess)
	}
	req := httptest.NewRequest("GET", "/api/tracklist/export?format=cue&id="+sess.ID, nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `FILE "Recording 1.wav" WAVE`) {
		t.Fatalf("export CUE: %d\n%s", rec.Code, rec.Body.String())
	}
}

// #199 r2: with no recorder path, nothing is written to any drive.
func TestStockRecorderNoNewWAVWritesNothingOnDrives(t *testing.T) {
	media := t.TempDir()
	sess := filepath.Join(media, "USB1", "Sessions")
	if err := os.MkdirAll(sess, 0o755); err != nil {
		t.Fatal(err)
	}
	writeWAV(t, filepath.Join(sess, "Yesterday.wav"), time.Now().Add(-24*time.Hour))
	before := listDir(t, sess)
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1")
	recorderPost(t, s, "/api/broadcast/metadata?artist=A&title=B&deck=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=0")
	if got := listDir(t, sess); !slices.Equal(got, before) {
		t.Fatalf("Sessions changed without a new recording: %v -> %v", before, got)
	}
	if _, ok := s.TracklistManager().Latest(); !ok {
		t.Fatal("internal set must still be saved")
	}
}

// #199 r2: a normal deck boot passes no MediaRoot; the stock recording on /media must
// still get its sidecars.
func TestStockRecorderSidecarsWithoutConfiguredMediaRoot(t *testing.T) {
	media := t.TempDir()
	sess := filepath.Join(media, "SD", "Sessions")
	if err := os.MkdirAll(sess, 0o755); err != nil {
		t.Fatal(err)
	}
	old := stockRecordingRoot
	stockRecordingRoot = media
	t.Cleanup(func() { stockRecordingRoot = old })

	s := recorderTestServer(t, "")
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1")
	recorderPost(t, s, "/api/broadcast/metadata?artist=A&title=B&deck=1")
	wav := filepath.Join(sess, "Set.wav")
	writeWAV(t, wav, time.Time{})
	recorderPost(t, s, "/api/tracklist?recorderActive=0&audioFile="+url.QueryEscape(wav))
	if _, err := os.Stat(filepath.Join(sess, "Set.cue")); err != nil {
		t.Fatalf("no sidecars on default media root: %v (have %v)", err, listDir(t, sess))
	}
}

// #199 review on #524: B gets an unrelated WAV inside the set's time window, newer than
// A's real recording. Nothing may be written next to B's WAV.
func TestStockRecorderIgnoresNewerUnrelatedWAVOnOtherDrive(t *testing.T) {
	media := t.TempDir()
	sessA := filepath.Join(media, "USB A", "Sessions")
	sessB := filepath.Join(media, "USB B", "Sessions")
	for _, d := range []string{sessA, sessB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1")
	recorderPost(t, s, "/api/broadcast/metadata?artist=A&title=B&deck=1")
	wavA := filepath.Join(sessA, "Recording 1.wav")
	writeWAV(t, wavA, time.Now().Add(-2*time.Second))
	writeWAV(t, filepath.Join(sessB, "Unrelated.wav"), time.Now())
	beforeB := listDir(t, sessB)
	recorderPost(t, s, "/api/tracklist?recorderActive=0")
	if got := listDir(t, sessB); !slices.Equal(got, beforeB) {
		t.Fatalf("sidecars written beside an unrelated WAV on drive B: %v -> %v", beforeB, got)
	}
}

// #199 review on #524: no real recording, only B's WAV changed inside the window.
// The set stays in the console export; no drive gets sidecars.
func TestStockRecorderOnlyUnrelatedWAVUpdatedWritesNothing(t *testing.T) {
	media := t.TempDir()
	sessB := filepath.Join(media, "USB B", "Sessions")
	if err := os.MkdirAll(sessB, 0o755); err != nil {
		t.Fatal(err)
	}
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1")
	recorderPost(t, s, "/api/broadcast/metadata?artist=A&title=B&deck=1")
	writeWAV(t, filepath.Join(sessB, "Copied in.wav"), time.Now())
	before := listDir(t, sessB)
	recorderPost(t, s, "/api/tracklist?recorderActive=0")
	if got := listDir(t, sessB); !slices.Equal(got, before) {
		t.Fatalf("sidecars written without a recorder path: %v -> %v", before, got)
	}
	if _, ok := s.TracklistManager().Latest(); !ok {
		t.Fatal("internal set must still be saved")
	}
}

// #199: the recorder path may also come when the set starts, and is checked: it must be
// an existing .wav directly in <media>/<drive>/Sessions/.
func TestStockRecorderPathChecks(t *testing.T) {
	media := t.TempDir()
	sess := filepath.Join(media, "USB1", "Sessions")
	if err := os.MkdirAll(filepath.Join(sess, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "Sessions")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(sess, "Good.wav")
	writeWAV(t, good, time.Time{})
	writeWAV(t, filepath.Join(sess, "sub", "Deep.wav"), time.Time{})
	writeWAV(t, filepath.Join(outside, "Out.wav"), time.Time{})
	if err := os.WriteFile(filepath.Join(sess, "Notes.mp3"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(good, filepath.Join(sess, "Link.wav")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		filepath.Join(sess, "sub", "Deep.wav"),
		filepath.Join(outside, "Out.wav"),
		filepath.Join(sess, "Notes.mp3"),
		filepath.Join(sess, "Link.wav"),
		filepath.Join(sess, "Missing.wav"),
		sess + "/../Sessions/Good.wav",
		"USB1/Sessions/Good.wav",
	} {
		if p, ok := stockRecordingPath(media, bad); ok {
			t.Errorf("accepted %q as %q", bad, p)
		}
	}
	if p, ok := stockRecordingPath(media, good); !ok || p != good {
		t.Fatalf("rejected %q", good)
	}

	before := listDir(t, outside)
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=1&audioFile="+url.QueryEscape(filepath.Join(outside, "Out.wav")))
	recorderPost(t, s, "/api/broadcast/metadata?artist=A&title=B&deck=1")
	recorderPost(t, s, "/api/tracklist?recorderActive=0")
	if got := listDir(t, outside); !slices.Equal(got, before) {
		t.Fatalf("wrote outside the media root: %v", got)
	}

	recorderPost(t, s, "/api/tracklist?recorderActive=1&audioFile="+url.QueryEscape(good))
	recorderPost(t, s, "/api/broadcast/metadata?artist=C&title=D&deck=2")
	recorderPost(t, s, "/api/tracklist?recorderActive=0")
	cue, err := os.ReadFile(filepath.Join(sess, "Good.cue"))
	if err != nil || !strings.Contains(string(cue), `FILE "Good.wav" WAVE`) {
		t.Fatalf("path given at start not used: %v\n%s", err, cue)
	}
}
