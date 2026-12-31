package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mixFixture(d int, title string, position int64) mixInput {
	return mixInput{mixPoint: mixPoint{Deck: d, Title: title, Artist: "Local", PositionMS: position, KeyName: "5A", BPM: 119},
		CurrentBPM: 120, DurationMS: 180000, Playing: true, Audible: true,
		TrackID: 503, UUID: "db-a", Net: "net://ab12/USB/private-path.wav"}
}

// 10 seconds of A alone, a four-second overlap and four seconds of B.
// Use deterministic times: no sleeps or timing margins in the audio tests.
func mixSimulate(change func(*mixFeed, int)) *mixSet {
	var m mixSet
	start := time.Unix(1700000000, 0)
	m.reset(start)
	for i := 0; i <= 18; i++ {
		now := start.Add(time.Duration(i) * time.Second)
		a, b := mixFixture(1, "Opening", int64(40000+i*1000)), mixFixture(4, "Second", int64(30000+i*1000))
		a.Audible = i < 14
		b.Audible = i >= 10
		f := mixFeed{Mix: true, Gig: true, At: now.UnixMilli(), Decks: []mixInput{a, b}}
		if change != nil {
			change(&f, i)
		}
		m.observe(f, now)
	}
	return &m
}

func TestPerformanceMixHandoff(t *testing.T) {
	m := mixSimulate(func(f *mixFeed, i int) {
		recording := int64(60000 + i*1000)
		f.RecordingMS = &recording
		if i >= 11 {
			p := 14
			d := &f.Decks[1]
			d.KeyOffset = 2
			d.Stems, d.Parts, d.Roll, d.FX = true, &p, "D1/4", "Echo 1"
		}
	})
	if len(m.log.Plays) != 2 || len(m.log.Mixes) != 1 {
		t.Fatalf("journal: %+v", m.log)
	}
	c := m.log.Mixes[0]
	if c.From.Deck != 1 || c.To.Deck != 4 || c.From.BPM != 120 || c.From.KeyName != "5A" ||
		c.From.PositionMS != 50000 || c.To.PositionMS != 40000 || c.FromEndMS != 54000 || c.ToEndMS != 44000 ||
		c.DurationMS != 4000 || c.Bars != 2 || c.RecordingMS == nil || *c.RecordingMS != 70000 {
		t.Fatalf("wrong transition coordinates: %+v", c)
	}
	want := []mixAction{{1000, 4, "key", "2"}, {1000, 4, "stems", "true"}, {1000, 4, "parts", "14"}, {1000, 4, "roll", "D1/4"}, {1000, 4, "fx", "Echo 1"}}
	if !slices.Equal(c.Events, want) {
		t.Fatalf("events: %+v", c.Events)
	}
	data, err := json.Marshal(m.log)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"private-path", "db-a", "net://", "trackId"} {
		if bytes.Contains(data, []byte(s)) {
			t.Fatalf("journal contains %q", s)
		}
	}
	if c := mixSimulate(nil).log.Mixes[0]; c.RecordingMS != nil {
		t.Fatal("invented a recording offset")
	}
}

func TestPerformanceMixRejectsFalseHandoffs(t *testing.T) {
	cases := map[string]func(*mixFeed, int){
		"seek": func(f *mixFeed, i int) {
			if i >= 12 {
				f.Decks[0].PositionMS += 30000
			}
		},
		"scratch": func(f *mixFeed, i int) { f.Decks[0].Scratch = i == 12 },
		"pause":   func(f *mixFeed, i int) { f.Decks[0].Playing = i != 12 },
		"stalled": func(f *mixFeed, i int) {
			if i >= 10 {
				f.Decks[1].PositionMS = 40000
			}
		},
		"muted": func(f *mixFeed, i int) { mask := 0; f.Decks[1].Stems = true; f.Decks[1].Parts = &mask },
		"cue":   func(f *mixFeed, i int) { f.Decks[1].Cue = true },
		"brief": func(f *mixFeed, i int) { f.Decks[1].Playing = i < 15 },
		"cut": func(f *mixFeed, i int) {
			if i == 15 {
				f.Decks[0].Audible = true
			}
		},
		"switch": func(f *mixFeed, i int) { f.Mix = i != 12 },
		"stale": func(f *mixFeed, i int) {
			if i >= 12 {
				f.At += 4000
			}
		},
		"reloaded": func(f *mixFeed, i int) {
			if i >= 12 {
				f.Decks[1].TrackID++
			}
		},
	}
	for name, change := range cases {
		m := mixSimulate(change)
		if len(m.log.Mixes) != 0 {
			t.Errorf("%s: false handoff %+v", name, m.log.Mixes)
		}
	}
	m := mixSimulate(func(f *mixFeed, i int) { f.Gig = false })
	if len(m.log.Plays) != 0 || len(m.log.Mixes) != 1 {
		t.Fatal("independent gig opt-out failed")
	}
	m = mixSimulate(func(f *mixFeed, i int) { f.Mix = false })
	if len(m.log.Plays) != 2 || len(m.log.Mixes) != 0 {
		t.Fatal("independent mix opt-out failed")
	}
	m = mixSimulate(func(f *mixFeed, i int) { f.Gig = i >= 12 })
	if len(m.log.Plays) != 0 {
		t.Fatal("backfilled a play while gig memory was disabled")
	}
}

func TestPerformanceMixIdentityAndSanitization(t *testing.T) {
	if performanceMixTrack("  Two   words ", "DJ") != performanceMixTrack("two words", "dj") ||
		performanceMixTrack("Two Words", "Other") == performanceMixTrack("two words", "dj") ||
		performanceMixTrack("Two Words", "DJ") == performanceMixTrack("Two Words (Club Edit)", "DJ") ||
		performanceMixFamily("Two Words (Club Edit)", "DJ") != performanceMixFamily("Two Words - Extended Mix", "dj") ||
		performanceMixFamily("Two Words (Part II)", "DJ") == performanceMixFamily("Two Words", "DJ") ||
		performanceMixArtist("Ren\u0065\u0301") != performanceMixArtist("René") {
		t.Fatal("inconsistent gig identities")
	}
	for _, s := range []string{"http://local/x", "/mnt/song", "x?auth=secret", "token=secret", "a\x1fb", `file:\song`} {
		if mixLabel(s, 160) != "" {
			t.Fatalf("unsafe label %q", s)
		}
	}
	if mixLabel("歌曲", 4) != "歌" {
		t.Fatal("cut a utf8 rune")
	}
	f := mixFeed{At: 10000, Decks: []mixInput{mixFixture(1, "A", 10000)}}
	f.Decks[0].Net += "?access_token=xxx"
	if !f.valid(10000) || f.Decks[0].Net != "" {
		t.Fatal("accepted signed stream as local")
	}
	if !mixLocalNet("net://ab12/(Unknown)/folder/a.wav") || mixLocalNet("net://ab12/(Unknown)/../media/a.wav") || mixLocalNet("net://a:b@ab12/USB/a.wav") {
		t.Fatal("incorrect local network path handling")
	}
	f.Decks = append(f.Decks, f.Decks...)
	if f.valid(10000) {
		t.Fatal("duplicate deck")
	}
}

func TestPerformanceMixSnapshotsAndBounds(t *testing.T) {
	s := &Server{}
	m := &s.performanceMix.set
	now := time.Now()
	m.reset(now)
	mask := 14
	d := mixFixture(3, "C", 80000)
	d.Stems, d.Parts = true, &mask
	m.observe(mixFeed{At: now.UnixMilli(), Decks: []mixInput{d}}, now)
	sample := s.performanceRadarSnapshot([2]int{3, 1})[0]
	radar, id, uuid := sample.state, sample.trackID, sample.uuid
	if radar.Deck != 3 || radar.BPM != 119 || radar.CurrentBPM != 120 || radar.PositionMS != 80000 ||
		radar.At != now.UnixMilli() || radar.Net != d.Net || !sample.muted || id != 503 || uuid != "db-a" {
		t.Fatal("invalid radar snapshot")
	}
	if next, plays, _ := s.performanceNextSnapshot(0); next.Deck != 3 || len(plays) != 0 {
		t.Fatal("no live automatic deck with memory off")
	}
	for i := 0; i <= mixMaxPlays; i++ {
		d.TrackID++
		for j := 0; j <= 8; j++ {
			now = now.Add(time.Second)
			d.PositionMS = 1000 * int64(j)
			m.observe(mixFeed{At: now.UnixMilli(), Gig: true, Decks: []mixInput{d}}, now)
		}
	}
	prev := m.log.Plays[len(m.log.Plays)-1].ID
	now = now.Add(5 * time.Second)
	for i := 0; i < 10; i++ {
		now = now.Add(time.Second)
		d.PositionMS = 14000 + 1000*int64(i)
		m.observe(mixFeed{At: now.UnixMilli(), Gig: true, Decks: []mixInput{d}}, now)
	}
	if m.log.Plays[len(m.log.Plays)-1].ID != prev {
		t.Fatal("sampler interruption duplicated a play")
	}
	m.last = time.Now().Add(-6 * time.Second)
	if next, plays, _ := s.performanceNextSnapshot(0); next.Deck != 0 || len(plays) != mixMaxPlays || plays[0].Path != "" {
		t.Fatal("stale live state, excess history or leaked path")
	}
	if frame := s.performanceRadarSnapshot([2]int{3, 1})[0]; frame.state.Deck != 0 || frame.trackID != 0 || frame.uuid != "" || frame.muted {
		t.Fatal("stale radar sample")
	}
}

func TestPerformanceMixRestoreAndEdits(t *testing.T) {
	dir := t.TempDir()
	open := func() *Server {
		s := &Server{cfg: Config{StateDir: dir}}
		t.Cleanup(s.closePerformanceMix)
		<-s.ensurePerformanceMix()
		return s
	}
	s := open()
	j := mixSimulate(nil).log
	s.performanceMix.mu.Lock()
	s.performanceMix.set.log = j
	s.performanceMix.changedLocked()
	s.performanceMix.mu.Unlock()
	s.closePerformanceMix()
	s = open()
	get := func() mixView {
		w := httptest.NewRecorder()
		s.handlePerformanceMix(w, httptest.NewRequest(http.MethodGet, "/api/performance/mix", nil))
		var view mixView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.Persistent == view.Pending {
			t.Fatalf("failed to restore: %s", w.Body)
		}
		return view
	}
	v := get()
	if !v.Persistent || v.Session != j.Session || len(v.Plays) != 2 || len(v.Mixes) != 1 || v.Plays[0].Title != "Second" || v.Mixes[0].From.Title != "Opening" {
		t.Fatalf("wrong order or lost memory %+v", v)
	}
	post := func(e mixEdit, status int) {
		b, _ := json.Marshal(e)
		w := httptest.NewRecorder()
		s.handlePerformanceMix(w, httptest.NewRequest(http.MethodPost, "/api/performance/mix", bytes.NewReader(b)))
		if w.Code != status {
			t.Fatalf("%v: got %d want %d", e, w.Code, status)
		}
	}
	post(mixEdit{Action: "deleteMix", ID: v.Mixes[0].ID}, 200)
	post(mixEdit{Action: "deletePlay", ID: v.Plays[0].ID, Session: v.Session}, 200)
	post(mixEdit{Action: "deletePlay", ID: v.Plays[0].ID}, 404)
	if v := get(); len(v.Mixes) != 0 || len(v.Plays) != 1 || v.Plays[0].Title != "Opening" {
		t.Fatal("failed to remove single records")
	}
	post(mixEdit{Action: "new"}, 200)
	post(mixEdit{Action: "clearPlay", Session: v.Session}, 409)
	s.closePerformanceMix()
	s = open()
	if next := get(); !next.Persistent || next.Session == j.Session || len(next.Plays) != 0 || len(next.Mixes) != 0 {
		t.Fatal("reset did not persist")
	}
	if st, err := os.Stat(filepath.Join(dir, mixStateFile)); err != nil || st.Mode().Perm()&0077 != 0 {
		t.Fatal("journal not private")
	}
}

func TestPerformanceMixFeed(t *testing.T) {
	s := &Server{}
	defer s.closePerformanceMix()
	post := func(f mixFeed, ip string, status int) string {
		b, _ := json.Marshal(f)
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/v1/enginex/performance/mix/feed", bytes.NewReader(b))
		r.RemoteAddr = ip + ":1337"
		w := httptest.NewRecorder()
		s.handlePerformanceMixFeed(w, r)
		if w.Code != status {
			t.Fatalf("got %d want %d (%s)", w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	f := mixFeed{At: time.Now().UnixMilli() - 100, Gig: true, Decks: []mixInput{mixFixture(1, "A", 10000)}}
	post(f, "192.0.2.1", 403)
	var reply mixIndexReply
	if err := json.Unmarshal([]byte(post(f, "127.0.0.1", 200)), &reply); err != nil || reply.Names == nil || len(*reply.Names) != 0 || reply.Revision == 0 {
		t.Fatal("no index on first read")
	}
	post(f, "127.0.0.1", 204)
	f.At++
	f.Revision = reply.Revision
	if strings.Contains(post(f, "127.0.0.1", 200), "names") {
		t.Fatal("resent unchanged index")
	}
	f.Decks[0].Deck = 5
	post(f, "127.0.0.1", 400)
}

func TestPerformanceMixPendingAndWriteFailure(t *testing.T) {
	s := &Server{}
	<-s.ensurePerformanceMix()
	m := &s.performanceMix
	// A manually driven writer keeps the pending state deterministic.
	m.wake = make(chan struct{}, 1)
	view := func(saved, pending bool) {
		t.Helper()
		w := httptest.NewRecorder()
		s.handlePerformanceMix(w, httptest.NewRequest(http.MethodGet, "/api/performance/mix", nil))
		var v mixView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Persistent != saved || v.Pending != pending {
			t.Fatalf("want saved=%t pending=%t, got %s", saved, pending, w.Body)
		}
	}
	view(false, false)
	dir := t.TempDir()
	path := filepath.Join(dir, mixStateFile)
	m.changedLocked()
	view(false, true)
	if !m.flush(dir, path) {
		t.Fatal("initial save failed")
	}
	view(true, false)
	w := httptest.NewRecorder()
	s.handlePerformanceMix(w, httptest.NewRequest(http.MethodPost, "/api/performance/mix", strings.NewReader(`{"action":"new"}`)))
	if w.Code != 200 {
		t.Fatalf("new: %s", w.Body)
	}
	view(false, true)
	if m.flush(path, filepath.Join(path, "impossible")) {
		t.Fatal("wrote through a non-directory")
	}
	view(false, false)
	if !m.flush(dir, path) {
		t.Fatal("retry failed")
	}
	view(true, false)
}

func TestPerformanceMixBadJournalRequiresNewSession(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, mixStateFile)
	original := []byte("incomplete old journal")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *Server {
		s := &Server{cfg: Config{StateDir: dir}}
		t.Cleanup(s.closePerformanceMix)
		<-s.ensurePerformanceMix()
		return s
	}
	s := open()
	s.performanceMix.mu.Lock()
	s.performanceMix.set.log = mixSimulate(nil).log
	s.performanceMix.changedLocked()
	s.performanceMix.mu.Unlock()
	s.closePerformanceMix()
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, original) {
		t.Fatal("overwrote an unreadable journal")
	}
	s = open()
	w := httptest.NewRecorder()
	s.handlePerformanceMix(w, httptest.NewRequest(http.MethodPost, "/api/performance/mix", strings.NewReader(`{"action":"new"}`)))
	s.closePerformanceMix()
	if j, ok := readMixJournal(path); !ok || j.Session == 0 || len(j.Plays) != 0 || w.Code != 200 {
		t.Fatal("new session failed to recover journal")
	}
}
