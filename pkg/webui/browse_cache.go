package webui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const (
	browseTTL         = 2 * time.Minute
	browseStale       = 24 * time.Hour
	browseRetry       = 5 * time.Second
	browseEntryBytes  = 2 << 20
	browseMemoryBytes = 4 << 20
	browseDiskBytes   = 64 << 20
	browseEntries     = 64
	// Count the warm reader against the same limit as foreground reads.
	// A large entry needs both its input and decoded representation.
	browseDiskReaders = 2
	browseMaxLoads    = 32
	// One serial pass, with at most 1/8 of the 32-bit deck's browse budget.
	browseWarmFiles = browseEntries / 8
	browseWarmBytes = browseMemoryBytes / 8
)

// Only metadata crosses this boundary. Providers, cookies, tokens, audio URLs,
// and download state are never serialized. URL fields stay in memory only.
// This also preserves ThumbURL and Preview, whose Track JSON tags omit them.
type browseTrack struct {
	providers.Track
	Thumb      string `json:"thumb,omitempty"`
	PreviewURL string `json:"previewUrl,omitempty"`
}
type browseData struct {
	Lists  []providers.Playlist `json:"lists,omitempty"`
	Tracks []browseTrack        `json:"tracks,omitempty"`
}

var (
	errBrowseTooLarge = errors.New("playlist too large")
	errBrowseBusy     = errors.New("metadata provider busy")
)

type browseEntry struct {
	data            []byte
	view            *browseData // immutable, only promoted after a foreground hit
	viewBytes       int
	at, used, retry time.Time
	disk            bool
	partial         bool
	err             error
}
type browseFlight struct {
	done chan struct{}
	data []byte
	err  error
}

// One waiter group per contended read. A request that arrived after an
// invalidation must be able to distinguish a discarded read from a disk miss.
type browseDiskWait struct {
	done     chan struct{}
	finalGen uint64
	stale    bool
}

type browseCache struct {
	// diskMu serializes publication and the oldest-first disk index.
	// Only the startup snapshot is shared (by copy) with the warm pass.
	diskMu sync.Mutex
	// Serializes only the final publish with clear, never reads, encoding or writes.
	publishMu sync.Mutex
	diskReads chan struct{}
	// Guarded by mu, not diskMu. A RAM clear can detach waiters, but
	// must not cancel deletion of an obsolete disk page. Bounded by activeLoads.
	discarding  map[string]*browseFlight
	diskReadOff bool // a failed unlink means old snapshots cannot be trusted
	diskStamp   os.FileInfo
	diskIndex   []browseDiskCandidate

	mu          sync.Mutex
	reading     map[string]*browseDiskWait // foreground disk reads; allocate a channel only on contention
	dir         string
	entries     map[string]*browseEntry
	flights     map[string]*browseFlight
	gen         map[string]uint64 // only tombstones for a currently outstanding read
	activeLoads int               // includes detached flights until their provider actually returns
	bytes       int
	viewBytes   int
	maxBytes    int
	maxEntries  int
	now         func() time.Time
	ttl, stale  time.Duration

	// Under mu: a one-shot startup index and the active warm pass. The
	// foreground path never needs diskMu to start or invalidate a pass.
	pending []browseDiskCandidate
	warm    *browseWarmPass
	epoch   uint64
}

type browseDiskCandidate struct {
	name string
	size int64
	at   time.Time
}

type browseWarmPass struct {
	done chan struct{}
	key  string // guarded by mu; a foreground read takes priority
}

func newBrowseCache(state string) *browseCache {
	dir := ""
	if state != "" {
		dir = filepath.Join(state, "cache", "browse-v1")
		if strings.HasPrefix(filepath.Clean(state), "/data/") {
			dir = "/data/enginex/cache/browse-v1"
		}
	}
	c := &browseCache{
		dir: dir, entries: map[string]*browseEntry{}, flights: map[string]*browseFlight{}, gen: map[string]uint64{},
		maxBytes: browseMemoryBytes, maxEntries: browseEntries, now: time.Now, ttl: browseTTL, stale: browseStale,
	}
	if dir != "" {
		c.diskReads = make(chan struct{}, browseDiskReaders)
		c.reading = make(map[string]*browseDiskWait)
		c.pruneDisk()
		c.pending = slices.Clone(c.diskIndex)
	}
	return c
}

// scheduleDiskPreload runs under mu after the first requested key has had
// its own disk lookup. Only snapshots that survived startup pruning qualify.
func (c *browseCache) scheduleDiskPreload(first string, now time.Time) *browseWarmPass {
	if len(c.pending) == 0 {
		return c.warm
	}
	files := c.pending
	c.pending = nil
	pass := &browseWarmPass{done: make(chan struct{})}
	c.warm = pass
	go c.preloadDisk(pass, files, first, now)
	return pass
}

// The index is ordered oldest first. Spend both the file and the byte
// budget on attempted reads, including corrupt or expired snapshots. Never
// evict a foreground entry to admit speculative data.
func (c *browseCache) preloadDisk(pass *browseWarmPass, files []browseDiskCandidate, first string, now time.Time) {
	defer func() {
		c.mu.Lock()
		if c.warm == pass {
			c.warm = nil
		}
		c.mu.Unlock()
		close(pass.done)
	}()
	remaining := browseWarmFiles
	budget := browseWarmBytes
	for i := len(files) - 1; i >= 0 && remaining > 0 && budget > 0; i-- {
		file := files[i]
		key := strings.TrimSuffix(file.name, ".json")
		if key == first || len(key) != sha256.Size*2 || file.size <= 0 || file.size > int64(budget) {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil {
			continue
		}

		c.mu.Lock()
		maxBytes, maxEntries := c.limits()
		limit := min(budget, maxBytes-c.bytes)
		if c.warm != pass || c.diskReadOff || limit <= 0 || len(c.entries) >= maxEntries {
			c.mu.Unlock()
			return
		}
		_, reading := c.reading[key]
		if reading || c.discarding[key] != nil || file.size > int64(limit) || c.entries[key] != nil || c.flights[key] != nil || c.gen[key] != 0 {
			c.mu.Unlock()
			continue
		}
		select {
		case c.diskReads <- struct{}{}:
		default:
			c.mu.Unlock()
			return // don't compete with a backlog of foreground reads
		}
		pass.key = key
		c.mu.Unlock()

		remaining--
		entry, n := c.readDiskLimited(key, now, limit)
		<-c.diskReads
		// Normalizing JSON may expand a short disk payload (e.g. HTML escapes).
		// Bound both the total flash traffic and the admitted memory.
		if entry != nil {
			n = max(n, len(entry.data))
		}
		budget -= n
		c.mu.Lock()
		if entry != nil && !c.diskReadOff && c.discarding[key] == nil && c.warm == pass && pass.key == key && c.entries[key] == nil &&
			c.flights[key] == nil && c.gen[key] == 0 && len(c.entries) < maxEntries && len(entry.data) <= maxBytes-c.bytes {
			if file.at.Before(now) {
				entry.used = file.at
			}
			c.insert(key, entry)
		}
		pass.key = ""
		c.mu.Unlock()
	}
}

func browseKey(provider, session, operation, id string) string {
	sum := sha256.Sum256([]byte(provider + "\x00" + session + "\x00" + operation + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

// A decoded hit can borrow immutable cache slices. A freshly decoded page
// already belongs to this request. Only get and browseTracks consume a read;
// both hand callers private slices for enrichment, sorting and title changes.
type browseRead struct {
	browseData
	shared bool
}

func (c *browseCache) get(ctx context.Context, key string, load func(context.Context) (browseData, error)) (browseData, error) {
	r, err := c.read(ctx, key, load)
	if r.shared {
		return r.clone(), err
	}
	return r.browseData, err
}

// Expired successes return immediately while one independent, bounded
// refresh runs; cold callers share the same flight.
func (c *browseCache) read(ctx context.Context, key string, load func(context.Context) (browseData, error)) (browseRead, error) {
	c.mu.Lock()
	now := c.now()
	e := c.entries[key]
	if e == nil && c.dir != "" && !c.diskReadOff && c.flights[key] == nil && c.discarding[key] == nil {
		epoch := c.epoch
		if err := c.lookupDisk(ctx, key, now); err != nil {
			c.mu.Unlock()
			return browseRead{}, err
		}
		if c.epoch != epoch {
			// A settings change or reclaim detached the original request.
			// Don't start another fetch with the old provider after that clear.
			c.mu.Unlock()
			return browseRead{}, errBrowseBusy
		}
		now, e = c.now(), c.entries[key]
	}
	// Cancellation must not spend a provider slot, start preloading or
	// refresh a stale page. Already running shared flights are unaffected.
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return browseRead{}, err
	}
	if len(c.pending) > 0 {
		c.scheduleDiskPreload(key, now)
	}
	if e != nil {
		e.used = now
		if e.partial && now.Before(e.retry) {
			data, cause := e.data, e.err
			c.mu.Unlock()
			v, _ := decodeBrowse(data)
			return browseRead{browseData: v}, cause
		}
		if !e.partial && e.data != nil && now.Sub(e.at) < c.stale {
			if (e.disk || now.Sub(e.at) >= c.ttl) && !now.Before(e.retry) {
				c.start(key, load)
			}
			view := e.view
			c.mu.Unlock()
			if view != nil {
				return browseRead{browseData: *view, shared: true}, nil
			}
			return c.decodeHit(key, e)
		}
		if e.err != nil && now.Before(e.retry) {
			err := e.err
			c.mu.Unlock()
			return browseRead{}, err
		}
	}
	f := c.start(key, load)
	c.mu.Unlock()
	if f == nil {
		return browseRead{}, errBrowseBusy
	}
	select {
	case <-ctx.Done():
		return browseRead{}, ctx.Err()
	case <-f.done:
		v, err := decodeBrowse(f.data)
		if f.err != nil {
			err = f.err
		}
		return browseRead{browseData: v}, err
	}
}

// lookupDisk enters and leaves with mu held. One foreground reader per key
// handles flash I/O and JSON decoding. Its caller publishes either an entry
// or a provider flight before releasing mu to followers.
func (c *browseCache) lookupDisk(ctx context.Context, key string, now time.Time) error {
	since := c.epoch
	for {
		if group, busy := c.reading[key]; busy {
			if group == nil {
				group = &browseDiskWait{done: make(chan struct{})}
				c.reading[key] = group
			}
			gen := c.gen[key]
			c.mu.Unlock()
			var err error
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-group.done:
			}
			c.mu.Lock()
			if err != nil {
				return err
			}
			if c.epoch != since || group.finalGen != gen {
				return errBrowseBusy
			}
			if !group.stale || c.diskReadOff || c.discarding[key] != nil || c.entries[key] != nil || c.flights[key] != nil {
				return nil
			}
			// The leader predated our clear/drop. It could not use the
			// snapshot, but we can retry it under the new generation.
			now = c.now()
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// No per-key state while queued. Recheck the key after waiting:
		// a different request may already have supplied this snapshot.
		select {
		case c.diskReads <- struct{}{}:
		default:
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				c.mu.Lock()
				return ctx.Err()
			case c.diskReads <- struct{}{}:
			}
			c.mu.Lock()
			if err := ctx.Err(); err != nil {
				<-c.diskReads
				return err
			}
			if c.epoch != since {
				<-c.diskReads
				return errBrowseBusy
			}
			now = c.now()
			if c.diskReadOff || c.discarding[key] != nil || c.entries[key] != nil || c.flights[key] != nil {
				<-c.diskReads
				return nil
			}
			if _, busy := c.reading[key]; busy {
				<-c.diskReads
				continue
			}
		}
		break
	}
	c.reading[key] = nil
	// Let an explicit lookup win even if the resulting refresh has
	// already discarded its tombstone when a slow speculative read ends.
	if c.warm != nil && c.warm.key == key {
		c.warm.key = ""
	}
	gen, epoch := c.gen[key], c.epoch
	c.mu.Unlock()
	entry := c.readDisk(key, now)
	<-c.diskReads
	c.mu.Lock()
	stale := c.gen[key] != gen || c.epoch != epoch
	c.finishDiskRead(key, gen, epoch, entry)
	if stale {
		return errBrowseBusy
	}
	return nil
}

// finishDiskRead runs under mu. A memory clear invalidates even a key that
// had no entry or provider flight when the read started.
func (c *browseCache) finishDiskRead(key string, gen, epoch uint64, entry *browseEntry) {
	if group := c.reading[key]; group != nil {
		group.finalGen = c.gen[key]
		group.stale = group.finalGen != gen || c.epoch != epoch
		close(group.done)
	}
	delete(c.reading, key)
	if entry != nil && !c.diskReadOff && c.discarding[key] == nil && c.entries[key] == nil && c.flights[key] == nil && c.gen[key] == gen && c.epoch == epoch {
		c.insert(key, entry)
	}
	delete(c.gen, key)
}

func (c *browseCache) drop(key string) {
	if c == nil {
		return
	}
	if c.dir != "" {
		// Remove first, while excluding writers. A reader already in
		// progress is invalidated under mu below.
		c.diskMu.Lock()
		defer c.diskMu.Unlock()
		c.removeDisk(key)
	}
	c.mu.Lock()
	if _, busy := c.reading[key]; busy {
		c.gen[key]++
	}
	if c.warm != nil && c.warm.key == key {
		c.warm.key = ""
	}
	delete(c.flights, key)
	delete(c.discarding, key)
	c.forgetEntry(key)
	c.mu.Unlock()
}

// clear forgets every entry; a load still running is not stored.
func (c *browseCache) clear() {
	if c == nil {
		return
	}
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.pending, c.warm = nil, nil
	clear(c.gen)
	clear(c.entries)
	// Waiters already holding a flight can finish. New callers must not
	// join the stale result, and its completion must not evict a successor.
	clear(c.flights)
	c.bytes, c.viewBytes = 0, 0
}

// clearMemory drops all in-memory cached entries while preserving any disk snapshots.
func (c *browseCache) clearMemory() { c.clear() }

// evictExpired drops in-memory entries older than c.ttl while keeping fresh
// entries warm for active browsing.
func (c *browseCache) evictExpired() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// A reclaim request must not race a speculative refill.
	c.pending, c.warm = nil, nil
	now := c.now()
	removed := 0
	c.releaseViewsBefore(time.Time{})
	for k, e := range c.entries {
		// A negative result has no snapshot timestamp or payload to reclaim.
		// Forgetting it here would hammer an offline provider or re-fetch an
		// over-limit playlist just when memory is tight.
		if e.data == nil && now.Before(e.retry) {
			continue
		}
		if now.Sub(e.at) > c.ttl {
			c.forgetEntry(k)
			removed++
		}
	}
	if c.bytes < 0 {
		c.bytes = 0
	}
	return removed
}

// start is called under mu. A cancelled browser request cannot cancel another
// browser's shared fetch, or the refresh of a stale page.
func (c *browseCache) start(key string, load func(context.Context) (browseData, error)) *browseFlight {
	if f := c.flights[key]; f != nil {
		return f
	}
	if c.activeLoads >= browseMaxLoads {
		return nil
	}
	c.activeLoads++
	f := &browseFlight{done: make(chan struct{})}
	c.flights[key] = f
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var data []byte
		var err error
		func() {
			defer func() {
				if recover() != nil {
					err = errors.New("browse provider failed")
				}
			}()
			var v browseData
			v, err = load(ctx)
			if err == nil || len(v.Lists) > 0 || len(v.Tracks) > 0 {
				var encodeErr error
				data, encodeErr = json.Marshal(v)
				if err == nil {
					err = encodeErr
				}
			}
		}()
		c.mu.Lock()
		invalidated := c.flights[key] != f
		now := c.now()
		maxBytes, _ := c.limits()
		fits := len(data) <= min(browseEntryBytes, maxBytes)
		persist := !invalidated && err == nil && fits
		oversized := !invalidated && err == nil && !persist
		tooLarge := !invalidated && errors.Is(err, errBrowseTooLarge)
		var status providers.StatusError
		revoked := !invalidated && errors.As(err, &status) && (status == 401 || status == 403)
		// A complete snapshot outlives a partial refresh unless its login was revoked.
		kept := c.entries[key]
		partial := !invalidated && !tooLarge && err != nil && len(data) > 0 && (revoked || kept == nil || kept.partial || kept.data == nil)
		if persist {
			c.insert(key, &browseEntry{data: data, at: now, used: now})
		} else if tooLarge {
			// A newly over-limit playlist is not a transient transport error.
			// Don't serve yesterday's prefix, or refetch thousands of tracks
			// every five seconds while the user keeps the page open.
			c.insert(key, &browseEntry{err: err, used: now, retry: now.Add(max(c.ttl, browseRetry))})
		} else if oversized {
			// Never keep returning an older small snapshot when a successful
			// refresh grew beyond the per-entry budget. Return it uncached.
			// Keep a tombstone until the old disk file is gone. A concurrent
			// reader must join this flight rather than reload that snapshot.
			c.insert(key, &browseEntry{used: now})
		} else if !invalidated && err != nil && !errors.Is(err, errBrowseBusy) {
			if partial && fits {
				// Keep the prefix with its error for native pagination, never as a
				// complete hit or a disk snapshot. Only another request retries it.
				c.insert(key, &browseEntry{data: data, partial: true, err: err, used: now, retry: now.Add(browseRetry)})
			} else if revoked {
				c.insert(key, &browseEntry{err: err, used: now, retry: now.Add(browseRetry)})
			} else if e := c.entries[key]; e != nil {
				if e.partial {
					// A larger, uncached prefix still belongs to the current
					// caller. Fall back to the old one only on an empty reply.
					if len(data) == 0 {
						data = e.data
					}
					var pending providers.StatusError
					if errors.As(e.err, &pending) && (pending == 401 || pending == 403) {
						err = errors.Join(pending, err)
					}
				}
				e.err, e.retry = err, now.Add(browseRetry)
			} else {
				c.insert(key, &browseEntry{err: err, used: now, retry: now.Add(browseRetry)})
			}
		}
		discard := c.dir != "" && (revoked || tooLarge || oversized || partial)
		if discard {
			if c.discarding == nil {
				c.discarding = make(map[string]*browseFlight)
			}
			c.discarding[key] = f
		}
		c.mu.Unlock()
		// Slow flash writes cannot hold up unrelated warm reads. Serialize disk
		// maintenance independently; atomic rename makes concurrent reads safe.
		if c.dir != "" && (persist || discard) {
			c.diskMu.Lock()
			c.mu.Lock()
			write := persist && c.flights[key] == f
			remove := discard && c.discarding[key] == f
			c.mu.Unlock()
			if write {
				c.persistDisk(key, data, now, f)
			} else if remove {
				c.removeDisk(key)
				c.mu.Lock()
				if c.discarding[key] == f {
					delete(c.discarding, key)
				}
				c.mu.Unlock()
			}
			c.diskMu.Unlock()
		}
		c.mu.Lock()
		if c.flights[key] == f {
			if oversized {
				c.forgetEntry(key)
			}
			delete(c.flights, key)
		}
		c.activeLoads--
		f.data, f.err = data, err
		close(f.done)
		c.mu.Unlock()
	}()
	return f
}

func decodeBrowse(data []byte) (browseData, error) {
	var v browseData
	err := json.Unmarshal(data, &v)
	return v, err
}

// One allocation for all nested artist lists. Limit each slice's capacity
// so appending a credit cannot overwrite the next track's credits.
func (v browseData) artistBuffer() []string {
	n := 0
	for i := range v.Tracks {
		n += len(v.Tracks[i].Artists)
	}
	return make([]string, n)
}

func copyBrowseArtists(dst, src []string) ([]string, []string) {
	if src == nil {
		return nil, dst
	}
	n := copy(dst, src)
	return dst[:n:n], dst[n:]
}

func (v browseData) clone() browseData {
	out := browseData{Lists: slices.Clone(v.Lists), Tracks: slices.Clone(v.Tracks)}
	artists := v.artistBuffer()
	for i := range out.Tracks {
		out.Tracks[i].Artists, artists = copyBrowseArtists(artists, v.Tracks[i].Artists)
	}
	return out
}

// Project straight into the caller's final Track slice. On a hot playlist
// avoid cloning an entire []browseTrack only to discard it after conversion.
func (r browseRead) providerTracks() []providers.Track {
	tracks := make([]providers.Track, len(r.Tracks))
	var artists []string
	if r.shared {
		artists = r.artistBuffer()
	}
	for i := range r.Tracks {
		t := &r.Tracks[i]
		tracks[i] = t.Track
		tracks[i].ThumbURL, tracks[i].Preview = t.Thumb, t.PreviewURL
		if r.shared {
			tracks[i].Artists, artists = copyBrowseArtists(artists, t.Artists)
		}
	}
	return tracks
}

// Charge the actual slice capacities on this architecture. The serialized
// length is an upper bound for the decoded string payload of our own JSON.
func (v browseData) cost(encoded int) int {
	n := encoded + int(reflect.TypeFor[browseData]().Size())
	n += cap(v.Lists) * int(reflect.TypeFor[providers.Playlist]().Size())
	n += cap(v.Tracks) * int(reflect.TypeFor[browseTrack]().Size())
	stringSize := int(reflect.TypeFor[string]().Size())
	for i := range v.Tracks {
		n += cap(v.Tracks[i].Artists) * stringSize
	}
	return n
}

// Only a second visit spends space on a decoded view. It must fit in
// unused cache bytes, and views together get at most 1/8 of the existing
// budget. Disk snapshots are being refreshed and are not promoted.
func (c *browseCache) decodeHit(key string, e *browseEntry) (browseRead, error) {
	v, err := decodeBrowse(e.data)
	if err != nil || e.disk || len(e.data) > browseMemoryBytes/8 {
		return browseRead{browseData: v}, err
	}
	n := v.cost(len(e.data))
	c.mu.Lock()
	maxBytes, _ := c.limits()
	// The first pages opened after boot must not monopolize the decoded
	// budget forever. Under pressure, retire only views idle for a full TTL,
	// and only if the new one could fit without evicting any raw metadata.
	budget := min(maxBytes/8, maxBytes-(c.bytes-c.viewBytes))
	save := c.entries[key] == e && e.view == nil && n <= budget
	if save && n > budget-c.viewBytes {
		c.releaseViewsBefore(c.now().Add(-c.ttl))
		save = n <= budget-c.viewBytes
	}
	if save {
		e.view, e.viewBytes = &v, n
		c.viewBytes += n
		c.bytes += n
	}
	c.mu.Unlock()
	return browseRead{browseData: v, shared: save}, nil
}

// Call with mu held. A zero cutoff discards every view before reclaim or
// eviction of any raw snapshot.
func (c *browseCache) releaseViewsBefore(cutoff time.Time) {
	if c.viewBytes == 0 {
		return
	}
	for _, e := range c.entries {
		if e.view == nil || (!cutoff.IsZero() && !e.used.Before(cutoff)) {
			continue
		}
		c.bytes -= e.viewBytes
		c.viewBytes -= e.viewBytes
		e.view, e.viewBytes = nil, 0
	}
}

func (c *browseCache) forgetEntry(key string) {
	if e := c.entries[key]; e != nil {
		c.bytes -= len(e.data) + e.viewBytes
		c.viewBytes -= e.viewBytes
		delete(c.entries, key)
	}
}

func (c *browseCache) limits() (int, int) {
	maxBytes, maxEntries := c.maxBytes, c.maxEntries
	if maxBytes <= 0 {
		maxBytes = browseMemoryBytes
	}
	if maxEntries <= 0 {
		maxEntries = browseEntries
	}
	return maxBytes, maxEntries
}

func (c *browseCache) insert(key string, e *browseEntry) {
	maxBytes, maxEntries := c.limits()
	c.forgetEntry(key)
	if len(e.data) > maxBytes {
		return
	}
	c.entries[key] = e
	c.bytes += len(e.data)
	if c.bytes > maxBytes {
		c.releaseViewsBefore(time.Time{})
	}
	for c.bytes > maxBytes || len(c.entries) > maxEntries {
		oldest := ""
		for k, v := range c.entries {
			if oldest == "" || v.used.Before(c.entries[oldest].used) {
				oldest = k
			}
		}
		c.forgetEntry(oldest)
	}
}

type browseDiskEntry struct {
	At   time.Time  `json:"at"`
	Data browseData `json:"data"`
}

func (c *browseCache) readDisk(key string, now time.Time) *browseEntry {
	entry, _ := c.readDiskLimited(key, now, browseEntryBytes)
	return entry
}

// Cap reads using the opened snapshot, not its possibly stale indexed size.
// Writers publish by atomic rename; a single allocation suffices even on armhf.
func (c *browseCache) readDiskLimited(key string, now time.Time, limit int) (*browseEntry, int) {
	if c.dir == "" || limit <= 0 {
		return nil, 0
	}
	path := filepath.Join(c.dir, key+".json")
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, 0
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(before, st) || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > int64(min(limit, browseEntryBytes)) {
		return nil, 0
	}
	b := make([]byte, int(st.Size()))
	n, err := io.ReadFull(f, b)
	if err != nil {
		return nil, n
	}
	var v browseDiskEntry
	preNTP := now.Year() < 2025
	if json.Unmarshal(b, &v) != nil || (!preNTP && (now.Sub(v.At) >= browseStale || v.At.After(now))) {
		return nil, n
	}
	data, err := json.Marshal(v.Data)
	if err != nil || len(data) > limit {
		return nil, n
	}
	return &browseEntry{data: data, at: v.At, used: now, disk: true}, n
}

func (c *browseCache) persistDisk(key string, data []byte, now time.Time, owner *browseFlight) {
	if c.dir == "" {
		return
	}
	v, err := decodeBrowse(data)
	if err != nil {
		return
	}
	// Even a signed artwork/preview URL can carry credentials. Persist no URL;
	// public metadata survives eviction, and a refresh restores artwork in memory.
	for i := range v.Tracks {
		v.Tracks[i].CoverURL, v.Tracks[i].Thumb, v.Tracks[i].PreviewURL = "", "", ""
	}
	b, err := json.Marshal(browseDiskEntry{now, v})
	if err != nil || len(b) > browseEntryBytes {
		// The metadata can fit while its timestamped envelope cannot.
		// Eviction must not make an older, smaller page reappear.
		c.removeDisk(key)
		return
	}
	// The space backstop may have removed the whole cache directory.
	current := c.diskCurrent()
	if !current && os.MkdirAll(c.dir, 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(c.dir, ".write-")
	if err != nil {
		return
	}
	tmp, name := f.Name(), key+".json"
	_, err = f.Write(b)
	st, statErr := f.Stat()
	closeErr := f.Close()
	if err != nil || closeErr != nil || !c.publishSnapshot(owner, name, tmp) {
		_ = os.Remove(tmp)
		return
	}
	if !current || statErr != nil {
		c.pruneDisk()
		return
	}
	c.forgetDisk(name)
	c.diskIndex = append(c.diskIndex, browseDiskCandidate{name, st.Size(), st.ModTime()})
	c.diskStamp = nil
	if c.trimDisk(true) {
		c.diskStamp, _ = os.Stat(c.dir)
	}
}

// A clear can finish while encoding or writing a large temp file. Recheck
// at the rename boundary. Hold no cache lock across filesystem operations.
func (c *browseCache) publishSnapshot(owner *browseFlight, name, tmp string) bool {
	// Use the same filename already allocated for the disk index.
	key, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return false
	}
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	c.mu.Lock()
	current := c.flights[key] == owner
	c.mu.Unlock()
	if !current || os.Rename(tmp, filepath.Join(c.dir, name)) != nil {
		return false
	}
	// Under diskMu: a superseded delete must not unlink this new snapshot.
	c.mu.Lock()
	delete(c.discarding, key)
	c.mu.Unlock()
	return true
}

// Disk maintenance runs under diskMu (or during construction). Reuse the
// file metadata until another component changes or replaces the directory.
func (c *browseCache) diskCurrent() bool {
	if c.diskStamp == nil {
		return false
	}
	st, err := os.Stat(c.dir)
	return err == nil && os.SameFile(c.diskStamp, st) && st.ModTime().Equal(c.diskStamp.ModTime())
}

func (c *browseCache) forgetDisk(name string) {
	for i, f := range c.diskIndex {
		if f.name == name {
			c.diskIndex = slices.Delete(c.diskIndex, i, i+1)
			return
		}
	}
}

func (c *browseCache) removeDisk(key string) {
	if c.dir == "" {
		return
	}
	name := key + ".json"
	current := c.diskCurrent()
	if err := os.Remove(filepath.Join(c.dir, name)); err != nil && !os.IsNotExist(err) {
		// Do not grow an unbounded per-key blacklist on a read-only volume.
		// Continue serving memory and provider results for this session.
		c.mu.Lock()
		c.diskReadOff = true
		c.mu.Unlock()
		return
	}
	c.forgetDisk(name)
	if current {
		c.diskStamp, _ = os.Stat(c.dir)
	}
}

func (c *browseCache) pruneDisk() {
	c.diskStamp, c.diskIndex = nil, nil
	if c.dir == "" {
		return
	}
	d, err := os.Open(c.dir)
	if err != nil {
		return
	}
	defer d.Close()

	// Even after interrupted cleanup, retain only the newest 64 candidates
	// plus one batch. Do not sort the entire directory or follow links.
	ok := true
	for {
		files, err := d.ReadDir(browseEntries)
		for _, f := range files {
			name := f.Name()
			if strings.HasPrefix(name, ".write-") && !f.IsDir() {
				_ = os.Remove(filepath.Join(c.dir, name))
				continue
			}
			if !strings.HasSuffix(name, ".json") || !f.Type().IsRegular() {
				continue
			}
			st, statErr := f.Info()
			if statErr != nil {
				ok = false
				continue
			}
			if !st.Mode().IsRegular() {
				continue
			}
			// A malformed large file must not evict every usable snapshot.
			if st.Size() <= 0 || st.Size() > browseEntryBytes {
				if os.Remove(filepath.Join(c.dir, name)) != nil {
					ok = false
				}
				continue
			}
			c.diskIndex = append(c.diskIndex, browseDiskCandidate{name, st.Size(), st.ModTime()})
		}
		if len(c.diskIndex) > browseEntries && !c.trimDisk(false) {
			ok = false
		}
		if err != nil {
			if c.trimDisk(true) && ok && err == io.EOF {
				c.diskStamp, _ = d.Stat()
			}
			return
		}
	}
}

// Keep the newest suffix. Apply the byte cap only after seeing every
// candidate, so an older late batch cannot displace newer large entries.
func (c *browseCache) trimDisk(final bool) bool {
	slices.SortFunc(c.diskIndex, func(a, b browseDiskCandidate) int {
		if n := a.at.Compare(b.at); n != 0 {
			return n
		}
		return strings.Compare(b.name, a.name)
	})
	remove := max(0, len(c.diskIndex)-browseEntries)
	if final {
		var size int64
		for i := len(c.diskIndex) - 1; i >= remove; i-- {
			size += c.diskIndex[i].size
			if size > browseDiskBytes {
				remove = i + 1
				break
			}
		}
	}
	ok := true
	for _, f := range c.diskIndex[:remove] {
		if err := os.Remove(filepath.Join(c.dir, f.name)); err != nil && !os.IsNotExist(err) {
			ok = false // Retry the scan on the next write.
		}
	}
	c.diskIndex = slices.Delete(c.diskIndex, 0, remove)
	return ok
}

// loadFor is load for the cache entry of account whose. The login can change while a load
// is on its way (it may take a minute): a DJ signs in beside the public profile he had
// typed, and the load goes on with his login. What it brings then belongs to nobody's
// entry: his private lists would be saved under the name of a profile anyone can type.
//
// After a sign-out the name is again the one the load began with, so those are counted.
func (g *tidalGateway) loadFor(session, whose string, p any, load func(context.Context) (browseData, error)) func(context.Context) (browseData, error) {
	signOuts := g.s.signOuts.Load()
	return func(ctx context.Context) (browseData, error) {
		data, err := load(ctx)
		if cloudCacheSession(session, p) == whose && g.s.signOuts.Load() == signOuts {
			return data, err
		}
		if err == nil {
			err = errBrowseBusy // the next request asks for the new login
		}
		return browseData{}, err
	}
}

func (g *tidalGateway) browseLists(ctx context.Context, v *Session) ([]providers.Playlist, error) {
	if v.Provider == "deezer" {
		g.s.deezerOpened()
	}
	whose := cloudCacheSession(v.ID, v.p)
	data, err := g.browse.get(ctx, browseKey(v.Provider, whose, "lists", ""), g.loadFor(v.ID, whose, v.p, func(ctx context.Context) (browseData, error) {
		lists, err := v.p.Playlists(ctx)
		return browseData{Lists: lists}, err
	}))
	return data.Lists, err
}

func (g *tidalGateway) browseTracks(ctx context.Context, provider, session string, p providers.Provider, id string) ([]providers.Track, error) {
	if provider == "deezer" {
		g.s.deezerOpened()
	}
	whose := cloudCacheSession(session, p)
	page, err := g.browse.read(ctx, browseKey(provider, whose, "tracks", id), g.loadFor(session, whose, p, func(ctx context.Context) (browseData, error) {
		tracks, err := p.Tracks(ctx, id)
		if len(tracks) > maxPlaylistTracks {
			return browseData{}, errBrowseTooLarge
		}
		out := make([]browseTrack, len(tracks))
		for i, t := range tracks {
			out[i] = browseTrack{t, t.ThumbURL, t.Preview}
		}
		return browseData{Tracks: out}, err
	}))
	return page.providerTracks(), err
}
