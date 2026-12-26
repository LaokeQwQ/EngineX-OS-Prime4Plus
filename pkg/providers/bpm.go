package providers

// Tempo and key for browsed tracks, from free public sources, kept in a file so a
// track is only looked up once. Lists never wait long for this: ReccoBeats' batch
// lookup gets a short wait (it keeps running behind the list, so a slow first
// connection still fills the cache) and everything else is looked up by a few
// background workers.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	DefaultReccoURL   = "https://api.reccobeats.com"
	defaultGetSongURL = "https://api.getsong.co"

	reccoBatch = 40
	// The batch itself is not tied to the list that started it: it finishes in the background.
	bpmBatchTimeout  = 30 * time.Second
	spotifyLookupGap = 2 * time.Second
	bpmRateLimitWait = 5 * time.Minute
	bpmQueueLimit    = 2000
	maxBPMEntries    = 20000
	// bpmSaveGap is the least time between two writes of the cache for single answers (Put).
	bpmSaveGap = 30 * time.Second
	// Per-track catalog lookups are network waits, so a few at a time cost no CPU. Spotify keeps
	// its own one-at-a-time gate, and Deezer calls are spaced by deezerGap.
	bpmLookupWorkers = 3
	// A list or a search typed letter by letter starts a batch each. Only this many run at once; a batch that
	// finds them all busy is not started, and its tracks take the per-track lookups instead (Enrich).
	maxBatchWorkers = 2
	// Preview analysis decodes audio on stream-sync's single background CPU: one at a time.
	bpmPreviewWorkers = 1
	// Deezer allows 50 requests per 5 seconds; this keeps the lookup workers well under it.
	deezerGap = 120 * time.Millisecond
)

// bpmListWait is how long a list waits for the batch lookup. 400 ms was less than a cold TCP and TLS
// connection to ReccoBeats over a deck's Wi-Fi, so the request was cancelled before its answer
// arrived, every time the list opened (#438). A variable only so that tests can shorten it.
var bpmListWait = 2 * time.Second

type BPMInfo struct {
	BPM float64 `json:"bpm"`
	Key string  `json:"key,omitempty"`
	// Measured marks a value analysed from the audio file on this deck. Catalog
	// values are only a preview for list rows and can never replace it.
	Measured bool `json:"measured,omitempty"`
}

// BPMConfig holds the optional keys of services that need one.
type BPMConfig struct {
	SoundCloudClientID string `json:"soundcloudClientId,omitempty"`
	SoundCloudSecret   string `json:"soundcloudClientSecret,omitempty"`
	SoundCloudToken    string `json:"soundcloudToken,omitempty"`
	GetSongBPMKey      string `json:"getSongBpmKey,omitempty"`
}

type BPMStore struct {
	Path, ConfigPath string
	HTTP             *http.Client
	ReccoURL         string
	SoundCloudURL    string
	GetSongURL       string
	DeezerURL        string
	// SoundCloudAuth is the token store shared with the SoundCloud source.
	SoundCloudAuth *SoundCloudAuth
	// Spotify returns the owner's login, if any, for finding a track's IDs.
	Spotify func() *Spotify
	// PreviewBPM estimates tempo and key from a preview clip, for tracks too new
	// for any catalog. It is the last resort and never replaces a measured value.
	PreviewBPM func(ctx context.Context, previewURL string) BPMInfo
	// PreviewAllowed overrides the accepted clip hosts in tests.
	PreviewAllowed func(*url.URL) bool

	mu            sync.Mutex
	loaded        bool
	known         map[string]BPMInfo
	tried         map[string]bool // lookups that found nothing, until the next restart
	queue         chan Track
	previews      chan Track
	queueActive   int // running workers of queue / previews; the channel is nil exactly when it is 0
	previewActive int
	waitTill      time.Time
	closed        bool
	workerCtx     context.Context
	cancelWorkers context.CancelFunc
	workers       sync.WaitGroup
	// batchBusy maps a ReccoBeats ID to the done channel of the batch asking for it, so the
	// page requests of one list share one lookup instead of repeating it.
	batchBusy   map[string]chan struct{}
	batchActive int // running batch goroutines, at most maxBatchWorkers
	// Spotify's own rate limit, separate from ReccoBeats'.
	spotifyWaitTill time.Time
	spotifyNext     time.Time
	spotifyGate     chan struct{}
	// Deezer's request spacing (deezerGap).
	deezerNext time.Time

	// dirty: a tempo is not on disk yet; saveTimer writes it, bpmSaveGap after the last write (at savedAt).
	dirty     bool
	savedAt   time.Time
	saveTimer *time.Timer
}

// workerContextLocked is the context every background lookup runs under; Close cancels it.
func (b *BPMStore) workerContextLocked() context.Context {
	if b.workerCtx == nil {
		b.workerCtx, b.cancelWorkers = context.WithCancel(context.Background())
	}
	return b.workerCtx
}

// deezerWait spaces the store's Deezer requests by deezerGap, however many workers ask.
func (b *BPMStore) deezerWait(ctx context.Context) error {
	// A cancelled lookup must not take a slot from the ones still running.
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	now := time.Now()
	at := b.deezerNext
	if at.Before(now) {
		at = now
	}
	b.deezerNext = at.Add(deezerGap)
	b.mu.Unlock()
	if wait := at.Sub(now); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// pacedTransport makes every request wait for the store's Deezer slot.
type pacedTransport struct {
	base http.RoundTripper
	wait func(context.Context) error
}

func (p pacedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := p.wait(r.Context()); err != nil {
		return nil, err
	}
	return p.base.RoundTrip(r)
}

// deezer is the Deezer client of the store's lookups, paced so that several workers cannot trip
// Deezer's quota (a quota error would look like a track nobody knows).
func (b *BPMStore) deezer() *Deezer {
	hc := client(b.HTTP)
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc.Transport = pacedTransport{base: base, wait: b.deezerWait}
	return &Deezer{BaseURL: b.DeezerURL, HTTP: hc}
}

type bpmEntry struct {
	track Track
	info  BPMInfo
}

func validBPM(bpm float64) bool {
	return !math.IsNaN(bpm) && !math.IsInf(bpm, 0) && bpm > 0 && bpm < 1000
}

func rateLimitDuration(err error) (time.Duration, bool) {
	if err == nil {
		return 0, false
	}
	var rl *RateLimited
	if errors.As(err, &rl) {
		if rl.RetryAfter > 0 {
			return rl.RetryAfter, true
		}
		return bpmRateLimitWait, true
	}
	var st StatusError
	if errors.As(err, &st) && st == http.StatusTooManyRequests {
		return bpmRateLimitWait, true
	}
	if strings.Contains(err.Error(), "HTTP 429") {
		return bpmRateLimitWait, true
	}
	return 0, false
}

func (b *BPMStore) ensureWorkerCtxLocked() context.Context {
	if b.workerCtx == nil {
		b.workerCtx, b.workerCancel = context.WithCancel(context.Background())
	}
	return b.workerCtx
}

// Close cancels background BPM/preview workers and waits for them to exit.
func (b *BPMStore) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	cancel := b.workerCancel
	if b.queue != nil {
		close(b.queue)
	}
	if b.previews != nil {
		close(b.previews)
	}
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	b.wg.Wait()
}

func (b *BPMStore) spotifySlot() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.spotifyGate == nil {
		b.spotifyGate = make(chan struct{}, 1)
	}
	return b.spotifyGate
}

func bpmKey(t Track) string { return t.Provider + ":" + t.ID }

func (b *BPMStore) load() {
	if b.loaded {
		return
	}
	b.loaded = true
	b.known = map[string]BPMInfo{}
	b.tried = map[string]bool{}
	if data, err := os.ReadFile(b.Path); err == nil {
		_ = json.Unmarshal(data, &b.known)
		for k, v := range b.known {
			if !validBPM(v.BPM) {
				delete(b.known, k)
			}
		}
	}
}

// Put records a tempo for a track. A measured value replaces a looked-up one, and
// never the other way round.
//
// The cache is one file of up to 20,000 tracks, and writing it takes 40 ms of CPU at that size (0.2 s on a deck), so single answers are
// written at most every bpmSaveGap and when the store is closed. A lost one is only looked up again.
func (b *BPMStore) Put(t Track, info BPMInfo) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.recordLocked(t, info) {
		return nil
	}
	if wait := time.Until(b.savedAt.Add(bpmSaveGap)); wait > 0 && !b.closed {
		if b.saveTimer == nil {
			b.saveTimer = time.AfterFunc(wait, b.flush)
		}
		return nil
	}
	return b.saveLocked()
}

// recordLocked keeps info for t, and reports whether that changed anything.
func (b *BPMStore) recordLocked(t Track, info BPMInfo) bool {
	if info.BPM <= 0 {
		return false
	}
	info.BPM = math.Round(info.BPM*10) / 10
	b.load()
	old, exists := b.known[bpmKey(t)]
	if old.Measured && !info.Measured || exists && old == info {
		return false
	}
	if !exists && len(b.known) >= maxBPMEntries {
		evicted := false
		for k, v := range b.known {
			if !v.Measured {
				delete(b.known, k)
				evicted = true
				break
			}
		}
		if !evicted {
			for k := range b.known {
				delete(b.known, k)
				break
			}
		}
	}
	b.known[bpmKey(t)] = info
	b.dirty = true
	return true
}

func (b *BPMStore) saveLocked() error {
	if b.saveTimer != nil {
		b.saveTimer.Stop()
		b.saveTimer = nil
	}
	b.dirty, b.savedAt = false, time.Now()
	err := SaveJSON(b.Path, b.known)
	b.dirty = err != nil // tried again with the next answer, and at Close
	return err
}

// flush writes what Put left for later.
func (b *BPMStore) flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dirty && !b.closed {
		_ = b.saveLocked()
	}
}

// Apply fills in what is already known.
func (b *BPMStore) Apply(tracks []Track) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	for i := range tracks {
		if v, ok := b.known[bpmKey(tracks[i])]; ok {
			tracks[i].BPM, tracks[i].Key = v.BPM, v.Key
		}
	}
}

// Enrich fills a list in place from the cache and one quick batch lookup. Lists must
// open at once, so the batch gets bpmListWait and keeps running behind the list when
// it is slower, and everything else is looked up behind the scenes and shows the next
// time the list opens.
func (b *BPMStore) Enrich(ctx context.Context, tracks []Track) {
	if b == nil {
		return
	}
	b.Apply(tracks)
	awaitBatches(ctx, b.startBatch(tracks), bpmListWait)
	b.Apply(tracks)
	for _, t := range tracks {
		// A track a batch is still asking about is left to it: when the batch ends, it hands over the ones it
		// could not answer (startBatch), so a slow answer is not looked up twice at the same time.
		if t.BPM == 0 && !b.batching(t) {
			b.enqueue(t)
		}
	}
}

// batching reports whether a batch lookup that has not ended is asking about the track.
func (b *BPMStore) batching(t Track) bool {
	id := reccoID(t)
	if id == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, busy := b.batchBusy[id]
	return busy
}

// awaitBatches waits for the batch lookups, but never longer than limit or the caller.
func awaitBatches(ctx context.Context, waits []chan struct{}, limit time.Duration) {
	if len(waits) == 0 {
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for _, done := range waits {
		select {
		case <-done:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// reccoID is how ReccoBeats names a track: by Spotify ID, or by ISRC for the others.
func reccoID(t Track) string {
	if t.Provider == "spotify" {
		return t.ID
	}
	return strings.ToUpper(strings.ReplaceAll(t.ISRC, "-", ""))
}

// startBatch asks ReccoBeats about the list's tracks without a tempo, in the background and
// under the store's own context: the list's request may end before a slow answer arrives, and
// the answer is cached all the same. A track an earlier request already asked about is not
// asked again; the returned channels close when the batches covering the list are done. At most
// maxBatchWorkers batches run: when they are all busy a new one is not started, its tracks are
// not marked busy, and the caller looks them up one by one.
func (b *BPMStore) startBatch(tracks []Track) []chan struct{} {
	var want []Track
	for _, t := range tracks {
		if t.BPM == 0 && reccoID(t) != "" {
			want = append(want, t)
		}
	}
	if len(want) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	if b.closed || time.Now().Before(b.waitTill) {
		return nil
	}
	if b.batchBusy == nil {
		b.batchBusy = map[string]chan struct{}{}
	}
	var waits []chan struct{}
	var fresh []Track
	seen := map[chan struct{}]bool{}
	for _, t := range want {
		// The copy in the caller's list may be older than the cache: a batch that ended since answered it.
		if b.known[bpmKey(t)].BPM > 0 {
			continue
		}
		if done, busy := b.batchBusy[reccoID(t)]; busy {
			if !seen[done] {
				seen[done] = true
				waits = append(waits, done)
			}
			continue
		}
		fresh = append(fresh, t)
	}
	if len(fresh) == 0 || b.batchActive >= maxBatchWorkers {
		return waits
	}
	done := make(chan struct{})
	for _, t := range fresh {
		b.batchBusy[reccoID(t)] = done
	}
	b.batchActive++
	parent := b.workerContextLocked()
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		ctx, cancel := context.WithTimeout(parent, bpmBatchTimeout)
		// Whatever ends the batch (an answer, the timeout, Close, a fault in decoding what a catalog sent) has
		// to free its tracks and its waiters, and a best-effort lookup must never stop the program.
		defer func() {
			_ = recover()
			cancel()
			b.mu.Lock()
			for _, t := range fresh {
				delete(b.batchBusy, reccoID(t))
			}
			b.batchActive--
			b.mu.Unlock()
			close(done)
			b.enqueueUnresolved(parent, fresh)
		}()
		b.batch(ctx, fresh)
	}()
	return append(waits, done)
}

// enqueueUnresolved hands the tracks a finished batch did not answer to the per-track lookups.
// Nothing is queued once the store is closing.
func (b *BPMStore) enqueueUnresolved(parent context.Context, tracks []Track) {
	if parent.Err() != nil {
		return
	}
	for _, t := range tracks {
		if !b.cached(t) {
			b.enqueue(t)
		}
	}
}

// cached reports whether the track's tempo is already known.
func (b *BPMStore) cached(t Track) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	return b.known[bpmKey(t)].BPM > 0
}

// claim reserves a track's lookup, reporting false if it was already tried.
func (b *BPMStore) claim(t Track) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	if b.tried[bpmKey(t)] {
		return false
	}
	if len(b.tried) >= maxBPMEntries {
		for k := range b.tried {
			delete(b.tried, k)
			break
		}
	}
	b.tried[bpmKey(t)] = true
	return true
}

// attempt looks a claimed track up. A lookup cut short says nothing about the
// track, so it stays eligible for the next listing. A batch that finished while the
// track waited in the queue has already answered.
func (b *BPMStore) attempt(ctx context.Context, t Track) {
	if b.cached(t) {
		return
	}
	info := b.lookup(ctx, t)
	if validBPM(info.BPM) {
		_ = b.Put(t, info)
		return
	}
	if ctx.Err() != nil || b.rateLimited() {
		b.mu.Lock()
		delete(b.tried, bpmKey(t))
		b.mu.Unlock()
		return
	}
	b.enqueuePreview(t)
}

// enqueuePreview hands a track no catalog knows to the preview worker. There is one
// worker because stream-sync runs on a single background CPU, so more would only
// take turns, and it never holds up a list.
func (b *BPMStore) enqueuePreview(t Track) {
	if b.PreviewBPM == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queueLocked(t, &b.previews, &b.previewActive, bpmPreviewWorkers, true)
}

// Close rejects new background work, cancels the workers and joins them.
// Producers never close a work channel; queue operations and retirement share mu.
func (b *BPMStore) Close() {
	b.mu.Lock()
	b.closed = true
	if b.cancelWorkers != nil {
		b.cancelWorkers()
	}
	b.mu.Unlock()
	b.workers.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dirty {
		_ = b.saveLocked()
	}
}

// queueLocked adds a track to a work channel and starts another worker for it, up to limit.
// The channel exists exactly while a worker runs (*active > 0), and the last worker to retire removes it.
func (b *BPMStore) queueLocked(t Track, slot *chan Track, active *int, limit int, preview bool) {
	if b.closed {
		return
	}
	if *slot == nil {
		*slot = make(chan Track, bpmQueueLimit)
	}
	select {
	case b.previews <- t:
	default:
		delete(b.tried, bpmKey(t))
		return
	}
	// A worker that finds nothing left retires at once; one that is not started would leave a track waiting
	// behind a long lookup while a worker is still free.
	if *active < limit {
		parent := b.workerContextLocked()
		*active++
		b.workers.Add(1)
		go b.runQueue(parent, slot, active, preview)
	}
}

func (b *BPMStore) runQueue(parent context.Context, slot *chan Track, active *int, preview bool) {
	defer b.workers.Done()
	for {
		b.mu.Lock()
		if b.closed || len(*slot) == 0 {
			// Retired under the producer lock; the last worker out removes the channel, and
			// a later enqueue can start a new worker.
			*active--
			if *active == 0 {
				*slot = nil
			}
			b.mu.Unlock()
			return
		}
		t := <-*slot
		b.mu.Unlock()
		if preview {
			if b.cached(t) {
				continue
			}
			ctx, cancel := context.WithTimeout(parent, time.Minute)
			if address := b.previewFor(ctx, t); address != "" {
				_ = b.Put(t, b.PreviewBPM(ctx, address))
			}
			cancel()
		}
	}
}

func isDeezerPreview(u *url.URL) bool {
	host := u.Hostname()
	return u.Scheme == "https" && (host == "dzcdn.net" || strings.HasSuffix(host, ".dzcdn.net"))
}

// previewFor finds the track's Deezer preview clip: by ID, ISRC or name, and last by
// the ISRC that the owner's Spotify knows for it.
func (b *BPMStore) previewFor(ctx context.Context, t Track) string {
	d := b.deezer()
	var found Track
	if t.Provider == "deezer" {
		found, _ = d.ByID(ctx, t.ID)
	}
	if found.Preview == "" && t.ISRC != "" {
		found, _ = d.ByISRC(ctx, strings.ReplaceAll(t.ISRC, "-", ""))
	}
	if found.Preview == "" {
		if results, err := d.Search(ctx, bpmQuery(t)); err == nil {
			found, _ = bestMatch(t, results)
		}
	}
	// Deezer's search misses obscure names that its ISRC lookup still knows.
	if found.Preview == "" && t.ISRC == "" && t.Provider != "spotify" {
		if c, ok := bestMatch(t, b.spotifySearch(ctx, t)); ok && c.ISRC != "" {
			found, _ = d.ByISRC(ctx, c.ISRC)
		}
	}
	u, err := url.Parse(found.Preview)
	if found.Preview == "" || err != nil {
		return ""
	}
	allowed := b.PreviewAllowed
	if allowed == nil {
		allowed = isDeezerPreview
	}
	if !allowed(u) {
		return ""
	}
	return found.Preview
}

func (b *BPMStore) enqueue(t Track) {
	if t.Provider == "soundcloud" || !b.claim(t) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queueLocked(t, &b.queue, &b.queueActive, bpmLookupWorkers, false)
}

func (b *BPMStore) rateLimited() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Now().Before(b.waitTill)
}

func (b *BPMStore) getSongRateLimited() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Now().Before(b.getSongWaitTill)
}

// get decodes a ReccoBeats JSON response. A 429 pauses ReccoBeats rather than retrying.
func (b *BPMStore) get(ctx context.Context, address string, headers http.Header, out any) error {
	err := JSON(ctx, b.HTTP, "GET", address, nil, headers, out)
	if wait, limited := rateLimitDuration(err); limited {
		b.mu.Lock()
		b.waitTill = time.Now().Add(wait)
		b.mu.Unlock()
	}
	return err
}

func (b *BPMStore) reccoURL() string {
	if b.ReccoURL != "" {
		return strings.TrimRight(b.ReccoURL, "/")
	}
	return DefaultReccoURL
}

type reccoFeatures struct {
	Href  string  `json:"href"`
	ISRC  string  `json:"isrc"`
	Tempo float64 `json:"tempo"`
	Key   *int    `json:"key"`
	Mode  *int    `json:"mode"`
}

func (r reccoFeatures) info() BPMInfo {
	info := BPMInfo{BPM: r.Tempo}
	if r.Key != nil && r.Mode != nil {
		info.Key = Camelot(*r.Key, *r.Mode)
	}
	return info
}

// batch asks ReccoBeats about every track with a Spotify ID or ISRC.
func (b *BPMStore) batch(ctx context.Context, tracks []Track) {
	byID := map[string]Track{}
	ids := []string{}
	for _, t := range tracks {
		if t.BPM != 0 {
			continue
		}
		id := reccoID(t)
		if id == "" {
			continue
		}
		if _, seen := byID[id]; !seen {
			byID[id] = t
			ids = append(ids, id)
		}
	}
	var matched []bpmEntry
	for start := 0; start < len(ids) && ctx.Err() == nil && !b.rateLimited(); start += reccoBatch {
		var r struct {
			Content []reccoFeatures `json:"content"`
		}
		q := url.Values{"ids": {strings.Join(ids[start:min(start+reccoBatch, len(ids))], ",")}}
		if b.get(ctx, b.reccoURL()+"/v1/audio-features?"+q.Encode(), nil, &r) != nil {
			break
		}
		// A page's answers are one write, not one for each track.
		b.mu.Lock()
		changed := false
		for _, v := range r.Content {
			t, ok := byID[strings.ToUpper(v.ISRC)]
			if !ok {
				t, ok = byID[v.Href[strings.LastIndex(v.Href, "/")+1:]]
			}
			if ok && b.recordLocked(t, v.info()) {
				changed = true
			}
		}
		if changed {
			_ = b.saveLocked()
		}
		b.mu.Unlock()
	}
	if len(matched) > 0 {
		_ = b.putBatch(matched)
	}
}

// lookup tries the per-track sources. Most catalogs only know a track by its ISRC
// or Spotify ID, which a NetEase track lacks, so the first steps find those by name.
func (b *BPMStore) lookup(ctx context.Context, t Track) BPMInfo {
	if t.Provider == "deezer" {
		// A Deezer playlist row carries neither tempo nor ISRC; the track's own page has both.
		if full, err := b.deezer().ByID(ctx, t.ID); err == nil {
			// ReccoBeats also knows the key, which a Deezer tempo lacks.
			if info := b.features(ctx, strings.ToUpper(strings.ReplaceAll(full.ISRC, "-", ""))); info.BPM > 0 {
				return info
			}
			if full.BPM > 0 {
				return BPMInfo{BPM: full.BPM}
			}
		}
	}
	steps := []func() BPMInfo{
		func() BPMInfo { return b.viaSpotify(ctx, t) },
		func() BPMInfo { return b.viaDeezer(ctx, t) },
		func() BPMInfo { return b.reccoSearch(ctx, t) },
	}
	cfg := b.Config()
	if cfg.GetSongBPMKey != "" {
		steps = append(steps, func() BPMInfo { return b.getSong(ctx, t, cfg.GetSongBPMKey) })
	}
	if cfg.SoundCloudToken != "" || (cfg.SoundCloudClientID != "" && cfg.SoundCloudSecret != "") {
		steps = append(steps, func() BPMInfo { return b.soundCloud(ctx, t, cfg) })
	}
	for _, step := range steps {
		if info := step(); validBPM(info.BPM) {
			return info
		}
	}
	return BPMInfo{}
}

// bpmQuery is what a catalog with real search is asked for.
func bpmQuery(t Track) string { return primaryArtist(t) + " " + bpmMainTitle(t.Title) }

func isLatin(s string) bool {
	for _, r := range s {
		if r > unicode.MaxLatin1 {
			return false
		}
	}
	return true
}

// bestMatch picks the catalog's version of a track. A name written in Chinese is
// often spelled differently elsewhere (张震岳, A-Yue Chang), and the search already
// included it, so for those the title decides. Latin names must match.
func bestMatch(t Track, found []Track) (Track, bool) {
	for _, match := range []func(Track, string, []string) bool{sameSong, sameMainTitle} {
		for _, c := range found {
			if match(t, c.Title, c.Artists) {
				return c, true
			}
		}
	}
	if !isLatin(primaryArtist(t)) {
		for _, c := range found {
			if bpmWords(bpmMainTitle(c.Title)) == bpmWords(bpmMainTitle(t.Title)) && bpmWords(c.Title) != "" {
				return c, true
			}
		}
	}
	return Track{}, false
}

// features asks ReccoBeats about specific IDs and returns the first with a tempo.
func (b *BPMStore) features(ctx context.Context, ids ...string) BPMInfo {
	var known []string
	for _, id := range ids {
		if id != "" {
			known = append(known, id)
		}
	}
	if len(known) == 0 || b.rateLimited() {
		return BPMInfo{}
	}
	var r struct {
		Content []reccoFeatures `json:"content"`
	}
	if b.get(ctx, b.reccoURL()+"/v1/audio-features?"+url.Values{"ids": {strings.Join(known, ",")}}.Encode(), nil, &r) != nil {
		return BPMInfo{}
	}
	for _, v := range r.Content {
		if validBPM(v.Tempo) {
			return v.info()
		}
	}
	return BPMInfo{}
}

// spotifySearch is paced, because a list of unknown tracks would otherwise use up the
// login's rate limit, and then the owner's own Spotify lists stop opening too.
func (b *BPMStore) spotifySearch(ctx context.Context, t Track) []Track {
	if ctx.Err() != nil || b.Spotify == nil {
		return nil
	}
	s := b.Spotify()
	if s == nil {
		return nil
	}
	gate := b.spotifySlot()
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	defer func() { <-gate }()

	b.mu.Lock()
	now := time.Now()
	if now.Before(b.spotifyWaitTill) {
		b.mu.Unlock()
		return nil
	}
	wait := b.spotifyNext.Sub(now)
	b.mu.Unlock()
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	b.mu.Lock()
	now = time.Now()
	if now.Before(b.spotifyWaitTill) {
		b.mu.Unlock()
		return nil
	}
	b.spotifyNext = now.Add(spotifyLookupGap)
	b.mu.Unlock()
	found, err := s.Search(ctx, bpmQuery(t))
	if err != nil {
		if wait, limited := rateLimitDuration(err); limited {
			b.mu.Lock()
			b.spotifyWaitTill = time.Now().Add(wait)
			b.mu.Unlock()
		}
		return nil
	}
	return found
}

func (b *BPMStore) viaSpotify(ctx context.Context, t Track) BPMInfo {
	if b.Spotify == nil || t.Provider == "spotify" {
		return BPMInfo{}
	}
	found := b.spotifySearch(ctx, t)
	c, ok := bestMatch(t, found)
	if !ok {
		return BPMInfo{}
	}
	return b.features(ctx, c.ID, c.ISRC)
}

func (b *BPMStore) viaDeezer(ctx context.Context, t Track) BPMInfo {
	if t.Provider == "deezer" {
		return BPMInfo{}
	}
	d := b.deezer()
	found, err := d.Search(ctx, bpmQuery(t))
	if err != nil {
		return BPMInfo{}
	}
	c, ok := bestMatch(t, found)
	if !ok {
		return BPMInfo{}
	}
	full, err := d.ByID(ctx, c.ID)
	if err != nil {
		return BPMInfo{}
	}
	if info := b.features(ctx, full.ISRC); validBPM(info.BPM) {
		return info // ReccoBeats also knows the key
	}
	if validBPM(full.BPM) {
		return BPMInfo{BPM: full.BPM}
	}
	return BPMInfo{}
}

var (
	bpmEdition = regexp.MustCompile(`(?i)\(original( mix)?\)|\boriginal mix\b|\[original( mix)?\]`)
	// Everything after the song's own name: "(Club Mix)", "[Live]", ", av mix", " - Edit".
	bpmSuffix = regexp.MustCompile(`\s*[(\[].*$|\s*,.*$|\s+-\s+.*$`)
)

func bpmWords(s string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(bpmEdition.ReplaceAllString(s, " ")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// bpmMainTitle is the song's name without any version.
func bpmMainTitle(s string) string {
	if main := strings.TrimSpace(bpmSuffix.ReplaceAllString(s, "")); main != "" {
		return main
	}
	return strings.TrimSpace(s)
}

func primaryArtist(t Track) string {
	if len(t.Artists) > 0 {
		return t.Artists[0]
	}
	return strings.TrimSpace(strings.Split(t.Artist, ",")[0])
}

func sameArtist(t Track, artists []string) bool {
	want := bpmWords(primaryArtist(t))
	for _, a := range artists {
		if want != "" && bpmWords(a) == want {
			return true
		}
	}
	return false
}

// sameSong accepts a result only for the exact title by the same main artist.
func sameSong(t Track, title string, artists []string) bool {
	return bpmWords(title) == bpmWords(t.Title) && bpmWords(t.Title) != "" && sameArtist(t, artists)
}

// sameMainTitle is sameSong that ignores versions, for catalogs that name them
// differently. A list's tempo is only a preview, so a close version will do.
func sameMainTitle(t Track, title string, artists []string) bool {
	return bpmWords(bpmMainTitle(title)) == bpmWords(bpmMainTitle(t.Title)) && bpmWords(bpmMainTitle(t.Title)) != "" && sameArtist(t, artists)
}

// reccoSearch looks a song up by name: searchText matches track titles only, so
// adding the artist or a version finds nothing. The artist is checked afterwards.
func (b *BPMStore) reccoSearch(ctx context.Context, t Track) BPMInfo {
	if ctx.Err() != nil || b.rateLimited() {
		return BPMInfo{}
	}
	type result struct {
		ID      string `json:"id"`
		Title   string `json:"trackTitle"`
		Artists []struct {
			Name string `json:"name"`
		} `json:"artists"`
	}
	var r struct {
		Content []result `json:"content"`
	}
	q := url.Values{"searchText": {bpmMainTitle(t.Title)}}
	if b.get(ctx, b.reccoURL()+"/v1/track/search?"+q.Encode(), nil, &r) != nil {
		return BPMInfo{}
	}
	names := func(c result) []string {
		out := make([]string, len(c.Artists))
		for i, a := range c.Artists {
			out[i] = a.Name
		}
		return out
	}
	seen := make(map[string]bool, len(r.Content))
	// The exact version first, then any version of the song.
	for _, match := range []func(Track, string, []string) bool{sameSong, sameMainTitle} {
		for _, c := range r.Content {
			if ctx.Err() != nil || b.rateLimited() {
				return BPMInfo{}
			}
			if c.ID == "" || seen[c.ID] || !match(t, c.Title, names(c)) {
				continue
			}
			seen[c.ID] = true
			var f reccoFeatures
			if b.get(ctx, b.reccoURL()+"/v1/track/"+url.PathEscape(c.ID)+"/audio-features", nil, &f) == nil && validBPM(f.Tempo) {
				return f.info()
			}
		}
	}
	return BPMInfo{}
}

func (b *BPMStore) getSong(ctx context.Context, t Track, key string) BPMInfo {
	if ctx.Err() != nil || b.getSongRateLimited() {
		return BPMInfo{}
	}
	base := b.GetSongURL
	if base == "" {
		base = defaultGetSongURL
	}
	var r struct {
		Search []struct {
			Title  string `json:"title"`
			Tempo  string `json:"tempo"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"search"`
	}
	q := url.Values{"type": {"both"}, "lookup": {"song:" + t.Title + " artist:" + primaryArtist(t)}}
	err := JSON(ctx, b.HTTP, "GET", strings.TrimRight(base, "/")+"/search/?"+q.Encode(), nil, http.Header{"X-API-KEY": {key}}, &r)
	if err != nil {
		if wait, limited := rateLimitDuration(err); limited {
			b.mu.Lock()
			b.getSongWaitTill = time.Now().Add(wait)
			b.mu.Unlock()
		}
		return BPMInfo{}
	}
	for _, v := range r.Search {
		if tempo, err := strconv.ParseFloat(v.Tempo, 64); err == nil && validBPM(tempo) && sameSong(t, v.Title, []string{v.Artist.Name}) {
			return BPMInfo{BPM: tempo}
		}
	}
	return BPMInfo{}
}

// soundCloudTitle drops the "Artist - " many uploads start their title with.
func soundCloudTitle(s string) string {
	if i := strings.LastIndex(s, " - "); i >= 0 {
		return s[i+3:]
	}
	return s
}

// soundCloud reads tempo, or an ISRC for ReccoBeats, through the official API.
func (b *BPMStore) soundCloud(ctx context.Context, t Track, cfg BPMConfig) BPMInfo {
	s := &SoundCloud{BaseURL: b.SoundCloudURL, HTTP: b.HTTP, ClientID: cfg.SoundCloudClientID, Secret: cfg.SoundCloudSecret, Token: cfg.SoundCloudToken, Auth: b.SoundCloudAuth}
	found, err := s.Search(ctx, bpmQuery(t))
	if err != nil {
		return BPMInfo{}
	}
	for _, v := range found {
		if !sameMainTitle(t, soundCloudTitle(v.Title), v.Artists) {
			continue
		}
		if validBPM(v.BPM) {
			return BPMInfo{BPM: v.BPM, Key: v.Key}
		}
		if info := b.features(ctx, v.ISRC); validBPM(info.BPM) {
			return info
		}
	}
	return BPMInfo{}
}

// Config reads the optional service keys.
func (b *BPMStore) Config() BPMConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.configLocked()
}

func (b *BPMStore) configLocked() BPMConfig {
	var v BPMConfig
	if b.ConfigPath != "" {
		if data, err := os.ReadFile(b.ConfigPath); err == nil {
			_ = json.Unmarshal(data, &v)
		}
	}
	return v
}

// SaveConfig writes the optional service keys under b.mu so concurrent readers and writers serialize cleanly.
func (b *BPMStore) SaveConfig(v BPMConfig) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ConfigPath == "" {
		return errors.New("bpm: no configuration file")
	}
	return SaveJSON(b.ConfigPath, v)
}

// UpdateConfig atomically reads, modifies, and writes BPMConfig under b.mu.
func (b *BPMStore) UpdateConfig(fn func(*BPMConfig)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ConfigPath == "" {
		return errors.New("bpm: no configuration file")
	}
	v := b.configLocked()
	fn(&v)
	return SaveJSON(b.ConfigPath, v)
}

// Indexed by pitch class, C first.
var (
	camelotMajor  = [12]int{8, 3, 10, 5, 12, 7, 2, 9, 4, 11, 6, 1}
	camelotMinor  = [12]int{5, 12, 7, 2, 9, 4, 11, 6, 1, 8, 3, 10}
	camelotNameRe = regexp.MustCompile(`^([A-Ga-g])([#b]?)[\s:]*(m|min|minor|maj|major)?$`)
	camelotPitch  = map[string]int{"C": 0, "D": 2, "E": 4, "F": 5, "G": 7, "A": 9, "B": 11}
)

// Camelot converts a pitch class and mode (1 major, 0 minor) to e.g. "8A".
func Camelot(pitch, mode int) string {
	if pitch < 0 || pitch > 11 {
		return ""
	}
	if mode == 1 {
		return fmt.Sprintf("%dB", camelotMajor[pitch])
	}
	return fmt.Sprintf("%dA", camelotMinor[pitch])
}

// camelotFromName reads names such as "Am", "C#", "Bb minor" and SoundCloud's "F:min".
func camelotFromName(name string) string {
	m := camelotNameRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return ""
	}
	pitch := camelotPitch[strings.ToUpper(m[1])]
	switch m[2] {
	case "#":
		pitch++
	case "b":
		pitch--
	}
	mode := 1
	if strings.HasPrefix(m[3], "m") && m[3] != "maj" && m[3] != "major" {
		mode = 0
	}
	return Camelot((pitch+12)%12, mode)
}
