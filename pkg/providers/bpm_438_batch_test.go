package providers

// #438, QA pass: the background batch lookups are bounded and cleaned up whatever ends them, a slow
// batch is not looked up a second time track by track while it runs (and hands over what it could
// not answer when it ends), and the per-track workers and Deezer's spacing behave at their edges.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitUntil(t *testing.T, what string, within time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// roundTripFunc is an http.RoundTripper made of a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// deezerCatalog counts the catalog searches (the first step of a per-track lookup) by their query.
type deezerCatalog struct {
	srv *httptest.Server
	mu  sync.Mutex
	qs  []string
}

func newDeezerCatalog(t *testing.T) *deezerCatalog {
	d := &deezerCatalog{}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			d.mu.Lock()
			d.qs = append(d.qs, r.URL.Query().Get("q"))
			d.mu.Unlock()
		}
		io.WriteString(w, `{"data":[]}`)
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *deezerCatalog) searches(containing string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, q := range d.qs {
		if strings.Contains(q, containing) {
			n++
		}
	}
	return n
}

func (d *deezerCatalog) total() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.qs)
}

// heldRecco is a ReccoBeats whose batch answers wait until release is called.
type heldRecco struct {
	srv          *httptest.Server
	active, peak atomic.Int32
	calls        atomic.Int32
	mu           sync.Mutex
	asked        [][]string
	reply        string
	releaseOnce  sync.Once
	released     chan struct{}
}

func newHeldRecco(t *testing.T, reply string) *heldRecco {
	h := &heldRecco{reply: reply, released: make(chan struct{})}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio-features" {
			io.WriteString(w, `{"content":[]}`)
			return
		}
		n := h.active.Add(1)
		defer h.active.Add(-1)
		for {
			p := h.peak.Load()
			if n <= p || h.peak.CompareAndSwap(p, n) {
				break
			}
		}
		h.mu.Lock()
		h.asked = append(h.asked, strings.Split(r.URL.Query().Get("ids"), ","))
		h.mu.Unlock()
		h.calls.Add(1)
		select {
		case <-h.released:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, h.reply)
	}))
	// Cleanups run last in, first out: the release comes before the server's Close, which would otherwise
	// wait for handlers that wait for the release.
	t.Cleanup(h.srv.Close)
	t.Cleanup(h.release)
	return h
}

func (h *heldRecco) release() { h.releaseOnce.Do(func() { close(h.released) }) }

func (h *heldRecco) idsAsked() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked)
}

func (b *BPMStore) batchState() (active, busy int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.batchActive, len(b.batchBusy)
}

func closedWithin(ch chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// Rapid browsing or a search typed letter by letter starts a batch per request. Only maxBatchWorkers
// of them may be out at once; the rest are not started and hold nothing.
func TestBatchConcurrencyIsBoundedAndSlotsAreFreed(t *testing.T) {
	recco := newHeldRecco(t, reccoBatchReply)
	deezer := newDeezerCatalog(t)
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: recco.srv.URL, DeezerURL: deezer.srv.URL}
	defer b.Close()

	var started [][]chan struct{}
	var skipped int
	for i, isrc := range []string{"US1", "US2", "US3", "US4", "US5", "US6"} {
		waits := b.startBatch([]Track{{ID: isrc, Provider: "deezer", ISRC: isrc, Title: "Song", Artist: "Artist"}})
		if len(waits) == 0 {
			skipped++
			continue
		}
		started = append(started, waits)
		if i < maxBatchWorkers {
			waitUntil(t, "a batch to reach ReccoBeats", 3*time.Second, func() bool { return int(recco.calls.Load()) == len(started) })
		}
	}
	if len(started) != maxBatchWorkers || skipped != 6-maxBatchWorkers {
		t.Fatalf("%d batches started, %d skipped; want %d and %d", len(started), skipped, maxBatchWorkers, 6-maxBatchWorkers)
	}
	time.Sleep(150 * time.Millisecond) // a batch that should not exist would have arrived by now
	if got := recco.peak.Load(); int(got) != maxBatchWorkers {
		t.Fatalf("%d batches were out at once, want %d", got, maxBatchWorkers)
	}
	if active, busy := b.batchState(); active != maxBatchWorkers || busy != maxBatchWorkers {
		t.Fatalf("running %d, marked busy %d; want %d of each (a skipped batch must not mark its tracks)", active, busy, maxBatchWorkers)
	}

	recco.release()
	for _, waits := range started {
		for _, done := range waits {
			if !closedWithin(done, 3*time.Second) {
				t.Fatal("a batch never ended")
			}
		}
	}
	waitUntil(t, "the slots to be freed", 2*time.Second, func() bool { a, busy := b.batchState(); return a == 0 && busy == 0 })
	// The slots are free again: the next list gets its batch.
	waits := b.startBatch([]Track{{ID: "US9", Provider: "deezer", ISRC: "US9", Title: "Song", Artist: "Artist"}})
	if len(waits) != 1 || !closedWithin(waits[0], 3*time.Second) {
		t.Fatalf("a batch after the others ended: %v", waits)
	}
	if got := int(recco.calls.Load()); got != maxBatchWorkers+1 {
		t.Fatalf("ReccoBeats was asked %d times, want %d", got, maxBatchWorkers+1)
	}
}

// A list that finds every batch slot taken is not left without a lookup: its tracks go to the per-track
// workers at once, as if the batch had not been possible.
func TestEnrichLooksTracksUpOneByOneWhenEveryBatchSlotIsTaken(t *testing.T) {
	old := bpmListWait
	bpmListWait = 30 * time.Millisecond
	defer func() { bpmListWait = old }()
	recco := newHeldRecco(t, `{"content":[]}`)
	deezer := newDeezerCatalog(t)
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: recco.srv.URL, DeezerURL: deezer.srv.URL}
	defer b.Close()
	for i := range maxBatchWorkers {
		id := "US" + string(rune('A'+i))
		b.startBatch([]Track{{ID: id, Provider: "netease", ISRC: id, Title: "Held " + id, Artist: "Artist"}})
	}
	waitUntil(t, "the held batches", 3*time.Second, func() bool { return int(recco.calls.Load()) == maxBatchWorkers })

	list := []Track{{ID: "9", Provider: "netease", ISRC: "USZZ", Title: "Zulu", Artist: "Artist"}}
	b.Enrich(context.Background(), list)
	waitUntil(t, "the skipped track's own lookup", 3*time.Second, func() bool { return deezer.searches("Zulu") == 1 })
	if got := recco.calls.Load(); int(got) != maxBatchWorkers {
		t.Fatalf("a batch beyond the cap was sent (%d requests)", got)
	}
	if got := deezer.searches("Held"); got != 0 {
		t.Fatalf("the tracks a running batch holds were looked up one by one (%d searches)", got)
	}
}

// A batch that outlasts the list's wait is still running when the list's own request goes on to queue
// per-track lookups: the tracks it asks about must not be looked up a second time at the same time. When
// it ends, the ones it could not answer are handed over, once.
func TestSlowBatchTracksWaitForTheBatchBeforeAnyPerTrackLookup(t *testing.T) {
	old := bpmListWait
	bpmListWait = 40 * time.Millisecond
	defer func() { bpmListWait = old }()
	// The batch answers Alpha only.
	recco := newHeldRecco(t, `{"content":[{"href":"x","isrc":"USALPHA","tempo":120,"key":0,"mode":1}]}`)
	deezer := newDeezerCatalog(t)
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: recco.srv.URL, DeezerURL: deezer.srv.URL}
	defer b.Close()
	page := func() []Track {
		return []Track{
			{ID: "1", Provider: "netease", ISRC: "USALPHA", Title: "Alpha", Artist: "Artist"},
			{ID: "2", Provider: "netease", ISRC: "USBRAVO", Title: "Bravo", Artist: "Artist"},
			// No ISRC: no batch can know it, so it is looked up at once.
			{ID: "3", Provider: "netease", Title: "Charlie", Artist: "Artist"},
		}
	}

	start := time.Now()
	b.Enrich(context.Background(), page())
	if time.Since(start) > 400*time.Millisecond {
		t.Fatalf("the list waited %v for a slow batch", time.Since(start))
	}
	// The next page request of the same list, while the batch is still out.
	b.Enrich(context.Background(), page())
	waitUntil(t, "the track no batch can know to be looked up", 3*time.Second, func() bool { return deezer.searches("Charlie") == 1 })
	time.Sleep(200 * time.Millisecond)
	if n := deezer.searches("Alpha") + deezer.searches("Bravo"); n != 0 {
		t.Fatalf("%d per-track lookups ran for tracks the running batch was asking about", n)
	}
	if recco.calls.Load() != 1 {
		t.Fatalf("ReccoBeats was asked %d times", recco.calls.Load())
	}

	recco.release()
	waitUntil(t, "the unanswered track to be handed over", 3*time.Second, func() bool { return deezer.searches("Bravo") >= 1 })
	time.Sleep(300 * time.Millisecond) // a duplicate would show by now
	if n := deezer.searches("Bravo"); n != 1 {
		t.Fatalf("the unanswered track was looked up %d times, want 1", n)
	}
	if n := deezer.searches("Alpha"); n != 0 {
		t.Fatalf("the track the batch answered was looked up too (%d searches)", n)
	}
	list := page()
	b.Apply(list)
	if list[0].BPM != 120 || list[0].Key != "8B" {
		t.Fatalf("the batch's answer did not reach the cache: %+v", list[0])
	}
}

// A store that is closing must not turn a cancelled batch into a burst of per-track lookups.
func TestClosingTheStoreDoesNotHandOverACancelledBatchsTracks(t *testing.T) {
	recco := newHeldRecco(t, `{"content":[]}`)
	deezer := newDeezerCatalog(t)
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: recco.srv.URL, DeezerURL: deezer.srv.URL}
	waits := b.startBatch([]Track{{ID: "1", Provider: "netease", ISRC: "US1", Title: "Held", Artist: "Artist"}})
	waitUntil(t, "the batch", 3*time.Second, func() bool { return recco.calls.Load() == 1 })
	b.Close()
	if len(waits) != 1 || !closedWithin(waits[0], time.Second) {
		t.Fatal("Close left a waiter hanging")
	}
	if active, busy := b.batchState(); active != 0 || busy != 0 {
		t.Fatalf("Close left the batch bookkeeping: running %d, busy %d", active, busy)
	}
	time.Sleep(100 * time.Millisecond)
	if n := deezer.total(); n != 0 {
		t.Fatalf("%d lookups ran after Close", n)
	}
}

// A fault while a batch runs must free its tracks, its slot and whoever waits for it.
func TestAPanickingBatchFreesItsTracksSlotAndWaiters(t *testing.T) {
	var batches atomic.Int32
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: "http://recco.invalid", DeezerURL: "http://deezer.invalid"}
	b.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/audio-features" {
			batches.Add(1)
			panic("a catalog sent something the batch cannot read")
		}
		return nil, errors.New("offline") // the per-track lookups that follow
	})}
	defer b.Close()
	track := Track{ID: "1", Provider: "netease", ISRC: "US1", Title: "Song", Artist: "Artist"}
	for round := 1; round <= maxBatchWorkers+2; round++ { // more rounds than slots: a leaked slot would run out
		waits := b.startBatch([]Track{track})
		if len(waits) != 1 {
			t.Fatalf("round %d: no batch started (%v); a slot or a track is stuck", round, waits)
		}
		if !closedWithin(waits[0], 3*time.Second) {
			t.Fatalf("round %d: the waiter of a panicked batch hangs", round)
		}
		waitUntil(t, "the bookkeeping to be released", 2*time.Second, func() bool { a, busy := b.batchState(); return a == 0 && busy == 0 })
	}
	if int(batches.Load()) != maxBatchWorkers+2 {
		t.Fatalf("%d batches ran", batches.Load())
	}
}

// The list's copy of a track may be older than the cache: a batch for it would only repeat an answer.
func TestStartBatchSkipsATrackTheCacheAlreadyKnows(t *testing.T) {
	recco := newHeldRecco(t, `{"content":[]}`)
	recco.release()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: recco.srv.URL, DeezerURL: newDeezerCatalog(t).srv.URL}
	defer b.Close()
	known := Track{ID: "1", Provider: "netease", ISRC: "USKNOWN", Title: "Known", Artist: "Artist"}
	if err := b.Put(known, BPMInfo{BPM: 120}); err != nil {
		t.Fatal(err)
	}
	// The caller's copy was made before the Put: BPM 0.
	if waits := b.startBatch([]Track{known}); waits != nil {
		t.Fatalf("a batch was started for a known track: %v", waits)
	}
	if recco.calls.Load() != 0 {
		t.Fatal("ReccoBeats was asked about a known track")
	}
	// Beside an unknown one, only the unknown one is asked.
	unknown := Track{ID: "2", Provider: "netease", ISRC: "USUNKNOWN", Title: "Unknown", Artist: "Artist"}
	waits := b.startBatch([]Track{known, unknown})
	if len(waits) != 1 || !closedWithin(waits[0], 3*time.Second) {
		t.Fatalf("%v", waits)
	}
	asked := recco.idsAsked()
	if len(asked) != 1 || !slices.Equal(asked[0], []string{"USUNKNOWN"}) {
		t.Fatalf("asked %v", asked)
	}
	if _, busy := b.batchState(); busy != 0 {
		t.Fatalf("%d tracks still marked busy", busy)
	}
}

// A lookup that was cancelled before it asked must not take one of Deezer's spacing slots from the ones
// still running: every dead request used to push the next live one deezerGap further out.
func TestDeezerWaitOfACancelledLookupTakesNoSlot(t *testing.T) {
	b := &BPMStore{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 10 {
		if err := b.deezerWait(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("a cancelled wait returned %v", err)
		}
	}
	b.mu.Lock()
	next := b.deezerNext
	b.mu.Unlock()
	if !next.IsZero() {
		t.Fatalf("cancelled lookups reserved Deezer slots until %v", next)
	}
	start := time.Now()
	if err := b.deezerWait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > deezerGap/2 {
		t.Fatalf("a live lookup waited %v behind cancelled ones", waited)
	}
	// Live requests are still spaced.
	start = time.Now()
	if err := b.deezerWait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < deezerGap-30*time.Millisecond {
		t.Fatalf("two live requests were %v apart, want %v", waited, deezerGap)
	}
	// And a request that is cancelled while it waits for its turn still reports it.
	b.mu.Lock()
	b.deezerNext = time.Now().Add(time.Hour)
	b.mu.Unlock()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	if err := b.deezerWait(ctx2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
}

// Two tracks that arrive one after the other must be looked up at the same time: the second one used to wait
// for the first lookup to end (or for a third track to arrive), because no second worker was started while
// the first had already taken its track.
func TestTwoBackToBackLookupsEngageTwoWorkers(t *testing.T) {
	var active, peak atomic.Int32
	both := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			io.WriteString(w, `{"content":[]}`)
			return
		}
		n := active.Add(1)
		defer active.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if n >= 2 {
			once.Do(func() { close(both) })
		}
		select {
		case <-both:
		case <-time.After(2 * time.Second):
		}
		io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	b := &BPMStore{Path: filepath.Join(t.TempDir(), "bpm.json"), ReccoURL: srv.URL, DeezerURL: srv.URL}
	defer b.Close()

	b.enqueue(Track{ID: "1", Provider: "netease", Title: "One", Artist: "Artist"})
	// The first worker is now busy with its track, and the queue is empty.
	waitUntil(t, "the first lookup to be out", 3*time.Second, func() bool { return active.Load() == 1 })
	b.enqueue(Track{ID: "2", Provider: "netease", Title: "Two", Artist: "Artist"})
	if !closedWithin(both, time.Second) {
		t.Fatalf("the second track waited behind the first: %d lookup(s) at a time", peak.Load())
	}
	if peak.Load() != 2 {
		t.Fatalf("peak %d, want 2", peak.Load())
	}
	// The limit still holds: a burst never runs more than bpmLookupWorkers.
	for i := range 8 {
		b.enqueue(Track{ID: "x" + string(rune('a'+i)), Provider: "netease", Title: "Burst " + string(rune('a'+i)), Artist: "Artist"})
	}
	waitUntil(t, "the burst to be taken", 5*time.Second, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.queue == nil
	})
	if peak.Load() > bpmLookupWorkers {
		t.Fatalf("%d lookups ran at once, limit %d", peak.Load(), bpmLookupWorkers)
	}
}
