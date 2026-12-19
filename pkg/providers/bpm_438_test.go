package providers

// #438: tempo and key never showed in streaming lists. The batch lookup was cancelled after
// 400 ms (a cold connection to ReccoBeats takes longer on a deck's Wi-Fi), so nothing it asked
// ever reached the cache, and the per-track lookups ran one at a time.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const reccoBatchReply = `{"content":[{"href":"https://open.spotify.com/track/x","isrc":"US1","tempo":126.4,"key":9,"mode":0}]}`

// A first answer slower than the old 400 ms deadline still fills the list that waited for it.
func TestEnrichWaitsLongerThanTheOldDeadlineForAColdBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(700 * time.Millisecond)
		io.WriteString(w, reccoBatchReply)
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL}
	defer b.Close()
	tracks := []Track{{ID: "1", Provider: "deezer", ISRC: "US-1"}}
	start := time.Now()
	b.Enrich(context.Background(), tracks)
	if tracks[0].BPM != 126.4 || tracks[0].Key != "8A" {
		t.Fatalf("the list did not wait for the batch: %+v after %v", tracks[0], time.Since(start))
	}
	if time.Since(start) > bpmListWait+500*time.Millisecond {
		t.Fatalf("list waited %v", time.Since(start))
	}
}

// A batch slower than the list's wait is not thrown away: it lands in the cache, and the page
// requests of one list share it instead of asking ReccoBeats again.
func TestSlowBatchKeepsRunningBehindTheListAndIsShared(t *testing.T) {
	old := bpmListWait
	bpmListWait = 40 * time.Millisecond
	defer func() { bpmListWait = old }()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(400 * time.Millisecond)
		io.WriteString(w, reccoBatchReply)
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL}
	defer b.Close()
	page := func() []Track { return []Track{{ID: "1", Provider: "deezer", ISRC: "US1"}} }

	first := page()
	start := time.Now()
	b.Enrich(context.Background(), first)
	if time.Since(start) > 300*time.Millisecond {
		t.Fatalf("the list waited %v for a slow batch", time.Since(start))
	}
	if first[0].BPM != 0 {
		t.Fatalf("an unfinished batch filled the list: %+v", first[0])
	}
	// The next page request of the same list, while the batch is still out.
	second := page()
	b.Enrich(context.Background(), second)
	for range 200 {
		again := page()
		b.Apply(again)
		if again[0].BPM == 126.4 && again[0].Key == "8A" {
			if n := calls.Load(); n != 1 {
				t.Fatalf("ReccoBeats was asked %d times", n)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the batch never reached the cache")
}

func TestCloseCancelsAndJoinsARunningBatch(t *testing.T) {
	old := bpmListWait
	bpmListWait = 20 * time.Millisecond
	defer func() { bpmListWait = old }()
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL}
	b.Enrich(context.Background(), []Track{{ID: "1", Provider: "deezer", ISRC: "US1"}})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the batch never started")
	}
	done := make(chan struct{})
	go func() { b.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close left the batch running")
	}
	b.mu.Lock()
	leaked := len(b.batchBusy)
	b.mu.Unlock()
	if leaked != 0 {
		t.Fatalf("batch bookkeeping leaked: %d entries", leaked)
	}
	if got := b.startBatch([]Track{{ID: "2", Provider: "deezer", ISRC: "US2"}}); got != nil {
		t.Fatal("a closed store started a batch")
	}
}

// The per-track lookups were one worker: a list of unknown tracks took the sum of every wait.
func TestPerTrackLookupsRunInParallelUpToTheWorkerLimit(t *testing.T) {
	var active, peak atomic.Int32
	var mu sync.Mutex
	barrier := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" { // Deezer's catalog search is the first step every track takes
			io.WriteString(w, `{"content":[]}`)
			return
		}
		n := active.Add(1)
		defer active.Add(-1)
		mu.Lock()
		if n > peak.Load() {
			peak.Store(n)
		}
		mu.Unlock()
		if n >= bpmLookupWorkers {
			once.Do(func() { close(barrier) })
		}
		select {
		case <-barrier:
		case <-time.After(3 * time.Second):
		}
		io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL, DeezerURL: srv.URL}
	defer b.Close()
	var tracks []Track
	for _, id := range []string{"1", "2", "3", "4", "5", "6"} {
		tracks = append(tracks, Track{ID: id, Provider: "netease", Title: "Song " + id, Artist: "Artist"})
	}
	b.Enrich(context.Background(), tracks)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		idle := b.queue == nil
		b.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := peak.Load(); got != bpmLookupWorkers {
		t.Fatalf("lookups ran %d at a time, want %d", got, bpmLookupWorkers)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.queue != nil || b.queueActive != 0 {
		t.Fatalf("workers did not retire: queue=%v active=%d", b.queue != nil, b.queueActive)
	}
}

// The preview analyser decodes audio on one CPU: it stays a single worker.
func TestPreviewAnalysisStaysOneAtATime(t *testing.T) {
	var active, peak atomic.Int32
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json")}
	b.PreviewBPM = func(ctx context.Context, _ string) BPMInfo {
		n := active.Add(1)
		defer active.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		return BPMInfo{BPM: 100}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":1,"preview":"https://x.dzcdn.net/a"}`)
	}))
	defer srv.Close()
	b.DeezerURL = srv.URL
	defer b.Close()
	for _, id := range []string{"1", "2", "3", "4"} {
		b.enqueuePreview(Track{ID: id, Provider: "deezer"})
	}
	for range 300 {
		b.mu.Lock()
		idle := b.previews == nil
		b.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if peak.Load() != 1 {
		t.Fatalf("preview analysis ran %d at a time", peak.Load())
	}
}

// A Deezer playlist row has neither tempo nor ISRC. The track's own page has the ISRC, and
// ReccoBeats knows the tempo and key for it even where Deezer's tempo is 0.
func TestDeezerRowGetsTempoAndKeyThroughItsTrackPage(t *testing.T) {
	var recco atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/track/77":
			io.WriteString(w, `{"id":77,"title":"Song","isrc":"US-AAA2600001","bpm":0,"duration":200,"artist":{"name":"Artist"}}`)
		case "/v1/audio-features":
			recco.Add(1)
			if got := r.URL.Query().Get("ids"); got != "USAAA2600001" {
				t.Errorf("ids %q", got)
			}
			io.WriteString(w, `{"content":[{"href":"x","isrc":"USAAA2600001","tempo":123,"key":0,"mode":1}]}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL, DeezerURL: srv.URL}
	defer b.Close()
	track := Track{ID: "77", Provider: "deezer", Title: "Song", Artist: "Artist"}
	b.Enrich(context.Background(), []Track{track})
	for range 300 {
		list := []Track{track}
		b.Apply(list)
		if list[0].BPM == 123 && list[0].Key == "8B" {
			if recco.Load() != 1 {
				t.Fatalf("ReccoBeats asked %d times", recco.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a Deezer row never got its tempo and key")
}

// Deezer's own tempo is still used when ReccoBeats does not know the track.
func TestDeezerTempoIsTheFallbackWhenReccoBeatsDoesNotKnowTheTrack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/track/78":
			io.WriteString(w, `{"id":78,"title":"Song","isrc":"US-AAA2600002","bpm":97,"duration":200,"artist":{"name":"Artist"}}`)
		default:
			io.WriteString(w, `{"content":[]}`)
		}
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL, DeezerURL: srv.URL}
	defer b.Close()
	if info := b.lookup(context.Background(), Track{ID: "78", Provider: "deezer", Title: "Song", Artist: "Artist"}); info.BPM != 97 {
		t.Fatalf("%+v", info)
	}
}

// Several workers must not trip Deezer's quota: its requests keep deezerGap apart.
func TestDeezerRequestsAreSpacedAcrossWorkers(t *testing.T) {
	var mu sync.Mutex
	var stamps []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stamps = append(stamps, time.Now())
		mu.Unlock()
		io.WriteString(w, `{"id":1,"title":"T","duration":1,"artist":{"name":"A"}}`)
	}))
	defer srv.Close()
	b := &BPMStore{DeezerURL: srv.URL}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.deezer().ByID(context.Background(), "1"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(stamps) != 4 {
		t.Fatalf("%d requests", len(stamps))
	}
	if span := stamps[3].Sub(stamps[0]); span < 3*deezerGap-30*time.Millisecond {
		t.Fatalf("four requests in %v, want at least %v", span, 3*deezerGap)
	}
}

// A track a finished batch already answered is not looked up again by the queue.
func TestQueuedLookupSkipsATrackTheBatchAnswered(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"content":[]}`)
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL, DeezerURL: srv.URL}
	defer b.Close()
	track := Track{ID: "1", Provider: "netease", Title: "S", Artist: "A"}
	if err := b.Put(track, BPMInfo{BPM: 120}); err != nil {
		t.Fatal(err)
	}
	b.attempt(context.Background(), track)
	if calls.Load() != 0 {
		t.Fatalf("a known track was looked up again (%d requests)", calls.Load())
	}
}
