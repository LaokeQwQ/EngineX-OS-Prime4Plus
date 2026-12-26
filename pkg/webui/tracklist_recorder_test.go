package webui

import (
	"fmt"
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

// The posts the pack sends for one stock recording (#199, Auto Tracklist on Record).
type recorderDeck struct {
	t  *testing.T
	s  *Server
	id string
}

func startRecorderDeck(t *testing.T, s *Server, at time.Time, wav string) recorderDeck {
	t.Helper()
	engineWrites(t, wav)
	d := recorderDeck{t, s, fmt.Sprint(at.UnixMilli())}
	d.post("/api/tracklist?recorderActive=1&recording=" + d.id)
	return d
}

// engineWrites makes a /proc in which Engine has wav open for writing and every other path open for reading.
func engineWrites(t *testing.T, wav string, reads ...string) {
	t.Helper()
	old := engineProcRoot
	t.Cleanup(func() { engineProcRoot = old })
	engineProcRoot = t.TempDir()
	for pid, exe := range map[string]string{"77": "/usr/Engine/Engine", "78": "/usr/bin/other"} {
		dir := filepath.Join(engineProcRoot, pid)
		for _, d := range []string{"fd", "fdinfo"} {
			if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(exe+"\x00-d0\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths := reads
		if pid == "77" && wav != "" {
			paths = append([]string{wav}, reads...)
		}
		for i, p := range paths {
			flags := "0100000"
			if p == wav || pid == "78" {
				flags = "0100002"
			}
			n := fmt.Sprint(i + 5)
			if err := os.Symlink(p, filepath.Join(dir, "fd", n)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "fdinfo", n), []byte("pos:\t0\nflags:\t"+flags+"\nmnt_id:\t30\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The recording is the WAV Engine writes: not one it plays from the same folder, nor one another program has open.
func TestEngineRecordingWAVIsTheOneItWrites(t *testing.T) {
	media := t.TempDir()
	a, b := sessionsDir(t, media, "USB A"), sessionsDir(t, media, "USB B")
	rec, played := filepath.Join(a, "Session-0002.wav"), filepath.Join(a, "Session-0001.wav")
	engineWrites(t, rec, played, filepath.Join(b, "Other.wav"))
	if got := engineRecordingWAV(media); got != rec {
		t.Fatalf("got %q, want %q", got, rec)
	}
	for _, elsewhere := range []string{filepath.Join(media, "USB A", "Music", "x.wav"), filepath.Join(a, "notes.txt"), "/data/x.wav", ""} {
		engineWrites(t, elsewhere, played)
		if got := engineRecordingWAV(media); got != "" {
			t.Fatalf("with %q open for writing: got %q", elsewhere, got)
		}
	}
}

func (d recorderDeck) post(path string) {
	d.t.Helper()
	if rec := recorderPost(d.t, d.s, path); rec.Code != http.StatusOK {
		d.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
}

func (d recorderDeck) track(title string, deck int, pos float64, more string) {
	d.t.Helper()
	d.post(fmt.Sprintf("/api/broadcast/metadata?artist=DJ&title=%s&deck=%d&onsetMs=%d&recording=%s&recPos=%.1f%s",
		url.QueryEscape(title), deck, time.Now().UnixMilli(), d.id, pos, more))
}

// save is the DJ's Save: "" keeps the name Engine gave the WAV.
func (d recorderDeck) save(name string) {
	d.t.Helper()
	d.post("/api/tracklist?recorderActive=0&recording=" + d.id + "&saved=1&name=" + url.QueryEscape(name))
}

func (d recorderDeck) drop() {
	d.t.Helper()
	d.post("/api/tracklist?recorderActive=0&recording=" + d.id)
}

func sessionsDir(t *testing.T, media, drive string) string {
	t.Helper()
	dir := filepath.Join(media, drive, "Sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readText(t *testing.T, path string) string {
	t.Helper()
	return string(mustRead(t, path))
}

// The WAV stands still while the recording is paused, so its own position counts and not the clock.
func TestRecorderTracksSitAtTheirPlaceInTheWAV(t *testing.T) {
	media := t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	d := startRecorderDeck(t, s, time.Now().Add(-10*time.Minute), filepath.Join(dir, "Session-0001.wav"))
	d.track("One", 1, 0, "")
	d.track("Two", 2, 65.4, "") // ten minutes by the clock: nine of them paused
	writeWAV(t, filepath.Join(dir, "My Set.wav"), time.Time{})
	d.save("My Set")
	cue := readText(t, filepath.Join(dir, "My Set.cue"))
	if !strings.Contains(cue, `FILE "My Set.wav" WAVE`) || !strings.Contains(cue, "INDEX 01 00:00:00") || !strings.Contains(cue, "INDEX 01 01:05:30") {
		t.Fatalf("wrong places in the WAV:\n%s", cue)
	}
	if got := readText(t, filepath.Join(dir, "My Set.mixcloud.txt")); got != "00:00 DJ - One\n01:05 DJ - Two\n" {
		t.Fatalf("Mixcloud list:\n%s", got)
	}
}

// A Live Stream and a recording at the same time are two sets with their own times and their own end.
func TestRecorderSetBesideLiveStream(t *testing.T) {
	media := t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	s.TracklistManager().Start(time.Now().Add(-time.Hour), "Stream", "stream_and_tracklist", "")
	d := recorderDeck{t, s, ""}
	d.post(fmt.Sprintf("/api/broadcast/metadata?artist=DJ&title=Before&deck=1&onsetMs=%d", time.Now().Add(-30*time.Minute).UnixMilli()))
	d.post(fmt.Sprintf("/api/broadcast/metadata?artist=DJ&title=Now&deck=2&onsetMs=%d", time.Now().Add(-time.Minute).UnixMilli()))

	wav := filepath.Join(dir, "Session-0007.wav")
	d = startRecorderDeck(t, s, time.Now().Add(-3*time.Second), wav)
	d.track("Before", 1, 0, "&recOnly=1") // still in the mix: in the recording from 00:00, no news for the stream
	if now := s.broadcaster().Status().CurrentTrack; now != "DJ - Now" {
		t.Fatalf("the stream's title went back to %q", now)
	}
	d.track("Next", 2, 2, "")
	writeWAV(t, wav, time.Time{})
	d.save("")

	if got := readText(t, filepath.Join(dir, "Session-0007.mixcloud.txt")); got != "00:00 DJ - Before\n00:02 DJ - Next\n" {
		t.Fatalf("the recording's list:\n%s", got)
	}
	live, ok := s.TracklistManager().Active()
	if !ok || live.Title != "Stream" || len(live.Entries) != 3 {
		t.Fatalf("the stream's set must go on with its three tracks: ok=%v %+v", ok, live)
	}
	// And the other way round: ending the stream leaves the recording's set open.
	d = startRecorderDeck(t, s, time.Now().Add(-time.Second), wav)
	s.TracklistManager().Stop(time.Now())
	if rec, ok := s.TracklistManager().Active(); !ok || rec.Mode != "recorder" {
		t.Fatalf("the recording's set ended with the stream: ok=%v %+v", ok, rec)
	}
}

// stream-sync restarts in the middle of a recording: the set goes on, also when nothing but the stop is left.
func TestRecorderSetSurvivesStreamSyncRestart(t *testing.T) {
	media, state, ui := t.TempDir(), t.TempDir(), t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	setBoardForTest(t, "inmusic,jc11")
	boot := func() *Server {
		s := New(Config{AccessToken: "tok", StateDir: state, UIDir: ui, MediaRoot: media}, nil)
		s.RegisterBroadcastRoutes()
		return s
	}
	s := boot()
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	d := startRecorderDeck(t, s, time.Now().Add(-20*time.Minute), filepath.Join(dir, "Session-0001.wav"))
	d.track("One", 1, 5, "")
	s.Close()
	d.s = boot()
	d.track("Two", 2, 600, "")
	d.s.Close()
	d.s = boot()
	t.Cleanup(func() { d.s.Close() })
	writeWAV(t, filepath.Join(dir, "Long.wav"), time.Time{})
	d.save("Long")
	d.save("Long") // the answer to the first one was lost
	if got := readText(t, filepath.Join(dir, "Long.mixcloud.txt")); got != "00:05 DJ - One\n10:00 DJ - Two\n" {
		t.Fatalf("list after two restarts:\n%s", got)
	}
	if n := len(d.s.TracklistManager().Sessions()); n != 1 {
		t.Fatalf("one recording became %d sets", n)
	}
}

// Engine splits a recording at its file limit (4 GB): each file gets the list of its own stretch.
func TestRecorderSetOfASplitRecording(t *testing.T) {
	media := t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	d := startRecorderDeck(t, s, time.Now().Add(-time.Minute), filepath.Join(dir, "Session-0001.wav"))
	d.track("One", 1, 0, "")
	d.track("Two", 2, 8, "")
	d.track("Three", 1, 21.5, "")
	writeWAV(t, filepath.Join(dir, "Long.wav"), time.Now().Add(-24*time.Hour)) // the name is taken
	names := []string{"Long_1", "Long.part2", "Long.part3"}
	for i, seconds := range []int{10, 10, 5} { // 1000 bytes a second
		raw := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x02\x00\xfa\x00\x00\x00\xe8\x03\x00\x00\x04\x00\x10\x00data\x00\x00\x00\x00")
		if err := os.WriteFile(filepath.Join(dir, names[i]+".wav"), append(raw, make([]byte, seconds*1000)...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.save("Long")
	for i, want := range []string{"00:00 DJ - One\n00:08 DJ - Two\n", "00:00 DJ - Two\n", "00:00 DJ - Two\n00:02 DJ - Three\n"} {
		if got := readText(t, filepath.Join(dir, names[i]+".mixcloud.txt")); got != want {
			t.Errorf("%s:\n%swant\n%s", names[i], got, want)
		}
		if cue := readText(t, filepath.Join(dir, names[i]+".cue")); !strings.Contains(cue, `FILE "`+names[i]+`.wav" WAVE`) {
			t.Errorf("%s:\n%s", names[i], cue)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "Long.cue")); err == nil {
		t.Error("a list beside the older recording of that name")
	}
	if last, _ := s.TracklistManager().Latest(); len(last.Entries) != 3 || last.Entries[2].OffsetSec != 21.5 {
		t.Fatalf("the console keeps the whole set: %+v", last.Entries)
	}
}

// Engine never overwrites: the list goes beside the file it really wrote.
func TestRecorderSetFollowsEnginesNames(t *testing.T) {
	media := t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	for i, c := range []struct{ typed, wav string }{
		{"Session-0001.wav", "Session-0001_1.wav"}, // no name typed: Engine levels its own file into a new one
		{"Friday (1).wav", "Friday (1).wav"},
		{"Friday (1)", "Friday (1)_1.wav"},
		{"Friday (1)", "Friday (1)_2.wav"},
	} {
		d := startRecorderDeck(t, s, time.Now().Add(time.Duration(i-60)*time.Second), filepath.Join(dir, "Session-0001.wav"))
		d.track(c.wav, 1, 1, "")
		for _, name := range listDir(t, dir) { // what is there already is older than this recording
			old := time.Now().Add(time.Duration(i-100) * time.Second)
			if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
		writeWAV(t, filepath.Join(dir, c.wav), time.Time{})
		d.save(c.typed)
		if got := readText(t, filepath.Join(dir, strings.TrimSuffix(c.wav, ".wav")+".mixcloud.txt")); got != "00:01 DJ - "+c.wav+"\n" {
			t.Fatalf("saved as %q, file %s: %s", c.typed, c.wav, got)
		}
	}
	if n := len(listDir(t, dir)); n != 4*5 {
		t.Fatalf("four recordings with four files each, got %v", listDir(t, dir))
	}
}

// What ends without a saved WAV writes nothing on a drive, and the set stays in the console.
func TestRecorderSetWithoutItsWAVStaysInTheConsole(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(d recorderDeck, dir string)
	}{
		{"cleared by the DJ", func(d recorderDeck, _ string) { d.drop() }},
		{"switch turned off", func(d recorderDeck, _ string) { d.post("/api/ui?autoTracklist=0"); d.drop() }},
		{"drive pulled", func(d recorderDeck, dir string) {
			if err := os.RemoveAll(filepath.Dir(dir)); err != nil {
				d.t.Fatal(err)
			}
			d.save("")
		}},
		{"only an older WAV has the name", func(d recorderDeck, dir string) {
			writeWAV(d.t, filepath.Join(dir, "Old.wav"), time.Now().Add(-24*time.Hour))
			if err := os.Remove(filepath.Join(dir, "Session-0001.wav")); err != nil {
				d.t.Fatal(err)
			}
			d.save("Old")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			media := t.TempDir()
			dir, other := sessionsDir(t, media, "USB1"), sessionsDir(t, media, "USB2")
			s := recorderTestServer(t, media)
			recorderPost(t, s, "/api/ui?autoTracklist=1")
			temp := filepath.Join(dir, "Session-0001.wav")
			d := startRecorderDeck(t, s, time.Now().Add(-time.Minute), temp)
			writeWAV(t, temp, time.Time{})
			d.track("One", 1, 0, "")
			c.end(d, dir)
			for _, dir := range []string{dir, other} {
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if filepath.Ext(e.Name()) != ".wav" {
						t.Fatalf("%s written without a saved recording", e.Name())
					}
				}
			}
			if _, open := s.TracklistManager().Active(); open {
				t.Fatal("the set is still open")
			}
			if last, ok := s.TracklistManager().Latest(); !ok || len(last.Entries) != 1 {
				t.Fatalf("the console lost the set: %+v", last)
			}
		})
	}
}

// Engine went away in the middle: the new one says so, and the files go beside the WAV it left. The next recording is a new set.
func TestRecorderSetAfterEngineRestart(t *testing.T) {
	media := t.TempDir()
	dir := sessionsDir(t, media, "USB1")
	s := recorderTestServer(t, media)
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	left := filepath.Join(dir, "Session-0001.wav")
	d := startRecorderDeck(t, s, time.Now().Add(-time.Minute), left)
	d.track("One", 1, 0, "")
	writeWAV(t, left, time.Time{})
	d.post("/api/tracklist?recorderActive=0")
	d.post("/api/tracklist?recorderActive=0")
	if got := readText(t, filepath.Join(dir, "Session-0001.mixcloud.txt")); got != "00:00 DJ - One\n" {
		t.Fatalf("list beside the WAV Engine left:\n%s", got)
	}
	for i, name := range []string{"A", "B"} {
		d = startRecorderDeck(t, s, time.Now().Add(time.Duration(i-10)*time.Second), left)
		d.track(name, 1, 1, "")
		writeWAV(t, filepath.Join(dir, name+".wav"), time.Time{})
		d.save(name)
	}
	if got := readText(t, filepath.Join(dir, "B.mixcloud.txt")); got != "00:01 DJ - B\n" {
		t.Fatalf("two recordings in a row share a set:\n%s", got)
	}
	want := []string{"A.wav", "B.wav", "Session-0001.wav"} // nothing of the DJ's went away
	if got := slices.DeleteFunc(listDir(t, dir), func(n string) bool { return filepath.Ext(n) != ".wav" }); !slices.Equal(got, want) {
		t.Fatalf("recordings: %v", got)
	}
}

// The recording holds this unit's mixer only, so linked players neither get the set nor add their tracks to it.
func TestRecorderSetIsNotSharedWithLinkedPlayers(t *testing.T) {
	asked := make(chan string, 8)
	peer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- r.URL.Path }))
	defer peer.Close()
	s := recorderTestServer(t, t.TempDir())
	recorderPost(t, s, "/api/ui?autoTracklist=1")
	s.shadow.mu.Lock()
	s.shadow.peers = map[string]time.Time{peer.URL: time.Now()}
	s.shadow.mu.Unlock()
	d := startRecorderDeck(t, s, time.Now().Add(-time.Second), "")
	d.track("One", 1, 0, "")
	d.drop()
	select {
	case path := <-asked:
		t.Fatalf("a linked player was asked for %s", path)
	case <-time.After(300 * time.Millisecond):
	}
}
