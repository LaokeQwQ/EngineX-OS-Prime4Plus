package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestPerformanceNextOwnerAndInputs(t *testing.T) {
	s := New(Config{AccessToken: "console-code", StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: t.TempDir()}, nil)
	defer s.Close()
	ask := func(query string, authorized bool, want int) performanceNextReply {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/performance/next?"+query, nil)
		if authorized {
			r.Header.Set("Authorization", "Bearer console-code")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d (%s), want %d", query, w.Code, w.Body.String(), want)
		}
		var got performanceNextReply
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Items == nil || !got.TempoProxy || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("invalid response for %s: %s, %v", query, w.Body.String(), err)
			}
		}
		return got
	}
	ask("mode=local", false, http.StatusUnauthorized)
	for _, q := range []string{"deck=5", "deck=-1", "mode=load", "bpm=NaN", "bpm=301", "bpm=-1", "key=13B"} {
		ask(q, true, http.StatusBadRequest)
	}
	if got := ask("deck=2&mode=up", true, 200); got.Needs != "bpm" || got.Scanned != 0 {
		t.Fatalf("missing BPM: %+v", got)
	}
	if got := ask("mode=key", true, 200); got.Needs != "key" || got.Scanned != 0 {
		t.Fatalf("missing key: %+v", got)
	}
	if got := ask("deck=4&mode=key&key=Am&bpm=122.25", true, 200); got.Deck != 4 || got.Key != "8A" || got.BPM != 122.25 || got.Needs != "" {
		t.Fatalf("override: %+v", got)
	}
	if got := ask("deck=0&mode=local", true, 200); got.Needs != "" {
		t.Fatal("local fallback requires no loaded deck")
	}
}

func TestPerformanceNextTempoHarmonyAndSetHistory(t *testing.T) {
	var idx performanceNextIndex
	add := func(title, artist string, bpm float64, key string) {
		idx.rows = append(idx.rows, performanceNextRow{title: title, artist: artist, bpm: bpm, key: key, track: performanceMixTrack(title, artist), family: performanceMixFamily(title, artist), by: performanceMixArtist(artist)})
	}
	add("Current", "A", 129, "8A")
	add("played", "DJ", 129, "8A")
	add("Played (Sunrise Remix)", "DJ", 129, "8A")
	add("Another", "A", 129, "8A")
	add("Fresh", "B", 129, "9A")
	add("Calm", "C", 123, "11A")
	add("Steady", "D", 126, "")
	add("Too fast", "E", 137, "8A")
	current := deckState{Title: "Current", Artist: "A", BPM: 120, CurrentBPM: 126, KeyName: "Am"}
	played := []performanceNextPlayed{{Title: " PLAYED ", Artist: "dj"}}
	query := func(mode string) []performanceNextItem {
		q := performanceNextReply{Mode: mode, BPM: deckEffectiveBPM(current), Key: performanceNextKey(current.KeyName)}
		var items []performanceNextItem
		for _, c := range idx.rank(&q, current, played, nil) {
			items = append(items, c.item(&idx.rows[c.at], q.BPM))
		}
		return items
	}
	up := query("up")
	if len(up) != 3 || up[0].Title != "Fresh" || up[0].Delta != 3 || !slices.Contains(up[0].Reasons, "keyCompatible") || !slices.Contains(up[1].Reasons, "repeatArtist") || !slices.Contains(up[2].Reasons, "remix") {
		t.Fatalf("played/current filtering or version/artist ranking: %+v", up)
	}
	if got := query("down"); len(got) != 1 || got[0].Title != "Calm" || got[0].Delta != -3 || !slices.Contains(got[0].Reasons, "tempoDown") {
		t.Fatalf("down: %+v", got)
	}
	if got := query("stay"); len(got) != 1 || got[0].Title != "Steady" || got[0].Key != "" || !slices.Contains(got[0].Reasons, "tempoStable") {
		t.Fatalf("stay: %+v", got)
	}
	if got := query("key"); len(got) != 3 || got[0].Title != "Fresh" {
		t.Fatalf("incompatible key or tempo: %+v", got)
	}
	if len(query("local")) != 6 {
		t.Fatal("local fallback was tempo-gated")
	}
}

func TestPerformanceNextReadOnlyRevalidateAndNoStreams(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	s := &Server{cfg: Config{MediaRoot: filepath.Dir(root)}}
	var idx performanceNextIndex
	write := func(name string, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"pick.mp3", "current.wav", "stream.mp3", "other.mp3", "absent.mp3", "url.mp3"} {
		write(name, "data")
	}
	write("empty.flac", "")
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(outside, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.mp3")); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(`INSERT INTO Track(path,title,artist,bpmAnalyzed,key,isAnalyzed,isAvailable,uri) VALUES
  ('../pick.mp3','Pick','B',128,1,1,1,NULL),
  ('../current.wav','Already loaded','C',128,1,1,1,NULL),
  ('../stream.mp3','Stream','B',128,1,1,1,'streaming://TIDAL/Track/42'),
  ('../missing.mp3','Missing','B',128,1,1,1,NULL),
  ('../link.mp3','Outside','B',128,1,1,1,NULL),
  ('../empty.flac','Empty','B',128,1,1,1,NULL),
  ('../other.mp3','Not analyzed','B',128,1,0,1,NULL),
  ('../absent.mp3','Unavailable','B',128,1,1,0,NULL),
  ('../url.mp3','https://example.invalid/private?key=secret','B',128,1,1,1,NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	query := func() performanceNextReply {
		t.Helper()
		reply := performanceNextReply{Mode: "local", Items: []performanceNextItem{}}
		idx.suggest(context.Background(), s, &reply, deckState{Path: filepath.Join(root, "current.wav")}, nil, nil)
		if reply.Indexing || reply.Partial {
			t.Fatalf("small library not ready: %+v", reply)
		}
		return reply
	}
	orig := shadowDBIdentity(path)
	got := query()
	if len(got.Items) != 1 || got.Items[0].Title != "Pick" || got.Items[0].Key != "8A" || !got.Items[0].Analyzed || got.Items[0].Source != "local" || got.Scanned != 9 {
		t.Fatalf("local results: %+v", got)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), root) || strings.Contains(string(b), "secret") {
		t.Fatal("sensitive local metadata leaked")
	}
	expiry := idx.expires
	if err := os.Remove(filepath.Join(root, "pick.mp3")); err != nil {
		t.Fatal(err)
	}
	if got := query(); len(got.Items) != 0 || idx.expires != expiry || orig != shadowDBIdentity(path) {
		t.Fatalf("cached path wasn't re-checked or library was changed: %+v", got)
	}
	write("pick.mp3", "new")
	if _, err := db.Exec(`UPDATE Track SET title='Updated' WHERE title='Pick'`); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := query(); len(got.Items) != 1 || got.Items[0].Title != "Updated" {
		t.Fatalf("library change was ignored: %+v", got)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".gone"); err != nil {
		t.Fatal(err)
	}
	if got := query(); len(got.Items) != 0 || idx.scanned != 0 || len(idx.rows) != 0 {
		t.Fatal("removed library retained")
	}
}

func TestPerformanceNextSamplingAndNoWait(t *testing.T) {
	_, root, db := testlibrary.Create(t)
	s := &Server{cfg: Config{MediaRoot: filepath.Dir(root)}}
	// Sparse IDs, with more than a page at both ends. Exercise LIMIT and
	// sampling gaps without executing thousands of Engine insert triggers.
	_, err := db.Exec(`WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<129),
 sampled(i) AS (SELECT i FROM ids UNION ALL SELECT i+3967 FROM ids)
 INSERT INTO Track(id,path,title,bpmAnalyzed,isAnalyzed) SELECT i,'../'||i||'.wav','Song '||i,123,1 FROM sampled ORDER BY i`)
	if err != nil {
		t.Fatal(err)
	}
	var idx performanceNextIndex
	idx.mu.Lock()
	var reply performanceNextReply
	idx.suggest(context.Background(), s, &reply, deckState{}, nil, nil)
	idx.mu.Unlock()
	if !reply.Indexing || idx.scanned != 0 {
		t.Fatal("second caller must yield while the index is busy")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	idx.suggest(ctx, s, &reply, deckState{}, nil, nil)
	if idx.scanned != 0 {
		t.Fatal("cancelled request started reading")
	}
	for n := 0; n < nextPages; n++ {
		before := idx.scanned
		idx.refresh(context.Background(), s)
		if idx.scanned-before > 4*nextPageRows {
			t.Fatal("one poll used more than four pages")
		}
		if len(idx.todo) == 0 {
			break
		}
	}
	if len(idx.todo) != 0 || !idx.partial || idx.scanned != 2*nextPageRows || idx.textBytes > nextTextBytes || len(idx.rows) == 0 || idx.rows[0].title != "Song 1" || !slices.ContainsFunc(idx.rows, func(row performanceNextRow) bool { return row.title == "Song 4096" }) {
		t.Fatalf("sampling: scanned=%d kept=%d partial=%v todo=%d", idx.scanned, len(idx.rows), idx.partial, len(idx.todo))
	}
}

func TestPerformanceNextExcludesLoadedPeersWithoutArtistPenalty(t *testing.T) {
	media := t.TempDir()
	s := &Server{cfg: Config{MediaRoot: media}}
	a, b := mixFixture(1, "Lead", 30000), mixFixture(2, "Queued", 15000)
	b.Playing, b.Audible, b.Artist, b.Net = false, false, "Guest", "net://ab12/USB/queued.wav"
	idx := performanceNextIndex{volumes: []performanceNextVolume{{root: filepath.Join(media, "USB")}}}
	for i, title := range []string{"Queued", "Other tag", "Queued (Club Remix)", "Different"} {
		name := []string{"copy.wav", "queued.wav", "remix.wav", "different.wav"}[i]
		idx.rows = append(idx.rows, performanceNextRow{rel: name, title: title, artist: b.Artist, bpm: 120,
			track: performanceMixTrack(title, b.Artist), family: performanceMixFamily(title, b.Artist), by: performanceMixArtist(b.Artist)})
	}
	for i, gig := range []bool{false, true} {
		now := time.Now().Add(time.Duration(i) * time.Second)
		b.Playing = gig
		s.performanceMix.set.observe(mixFeed{At: now.UnixMilli(), Gig: gig, Decks: []mixInput{a, b}}, now)
		d, plays, peers := s.performanceNextSnapshot(0)
		if d.Deck != 1 || len(plays) != 0 || len(peers) != 1 || peers[0].Title != "Queued" || len(s.performanceMix.set.log.Plays) != 0 {
			t.Fatalf("gig=%t: mixed up queued and played tracks", gig)
		}
		choices := idx.rank(&performanceNextReply{Mode: "stay", BPM: 120}, d, plays, peers)
		if len(choices) != 2 {
			t.Fatalf("gig=%t: expected exact name and path exclusions, got %+v", gig, choices)
		}
		for _, c := range choices {
			if c.at < 2 || c.repeatArtist || c.remix {
				t.Fatalf("gig=%t: queued artist/edit penalty or duplicate %+v", gig, c)
			}
		}
	}
}

func BenchmarkPerformanceNextRank(b *testing.B) {
	// Same full index, changing tempo/key distance. Cold discards only the
	// score buffer to isolate the allocation savings from disk and parsing.
	for _, reuse := range []bool{false, true} {
		name := "cold"
		if reuse {
			name = "warm"
		}
		b.Run(name, func(b *testing.B) {
			var idx performanceNextIndex
			for i := 0; i < nextPageRows*nextPages; i++ {
				idx.rows = append(idx.rows, performanceNextRow{track: strconv.Itoa(i + 1), bpm: 112 + float64(i*7%27), key: performanceNextKeys[i%24]})
			}
			q := performanceNextReply{Mode: "local", BPM: 124, Key: "8A"}
			d := deckState{Title: "Reference", Artist: "Source"}
			idx.rank(&q, d, nil, nil)
			b.ReportAllocs()
			for b.Loop() {
				if !reuse {
					idx.scores = nil
				}
				rows := idx.rank(&q, d, nil, nil)
				if len(rows) != len(idx.rows) || rows[0].score > rows[len(rows)-1].score {
					b.Fatal("incomplete ranking")
				}
			}
		})
	}
}
