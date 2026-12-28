package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func TestBrowsePromotedViewIsPrivateAndBudgeted(t *testing.T) {
	c := newBrowseCache("")
	c.maxBytes = 64 << 10
	var calls atomic.Int32
	load := func(context.Context) (browseData, error) {
		calls.Add(1)
		return browseData{
			Lists: []providers.Playlist{{ID: "p", Title: "original"}},
			Tracks: []browseTrack{
				{Track: providers.Track{ID: "a", Artists: []string{"A", "B"}}, Thumb: "small"},
				{Track: providers.Track{ID: "b", Artists: []string{"C"}}, PreviewURL: "preview"},
				{Track: providers.Track{ID: "c"}},
			},
		}, nil
	}
	read := func() {
		v, err := c.get(context.Background(), "key", load)
		if err != nil || len(v.Lists) != 1 || len(v.Tracks) != 3 || v.Lists[0].Title != "original" ||
			v.Tracks[0].Thumb != "small" || v.Tracks[1].PreviewURL != "preview" || v.Tracks[2].Artists != nil ||
			strings.Join(v.Tracks[0].Artists, "") != "AB" || strings.Join(v.Tracks[1].Artists, "") != "C" {
			t.Errorf("mutation leaked into a hit: %+v %v", v, err)
			return
		}
		v.Lists[0].Title = "changed"
		v.Tracks[0].Artists[0] = "other"
		v.Tracks[0].Artists = append(v.Tracks[0].Artists, "added")
		if v.Tracks[1].Artists[0] != "C" {
			t.Error("appending into an adjacent artist list")
		}
		v.Tracks[0], v.Tracks[1] = v.Tracks[1], v.Tracks[0]
	}
	read()
	read()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(read)
	}
	wg.Wait()
	e := c.entries["key"]
	if calls.Load() != 1 || e == nil || e.view == nil || c.viewBytes == 0 || c.viewBytes > c.maxBytes/8 ||
		c.bytes != len(e.data)+c.viewBytes {
		t.Fatalf("calls=%d bytes=%d view=%d", calls.Load(), c.bytes, c.viewBytes)
	}
	// A new raw page has priority over opportunistic acceleration.
	extra := c.maxBytes - len(e.data)
	c.insert("pressure", &browseEntry{data: make([]byte, extra), at: c.now(), used: c.now()})
	if len(c.entries) != 2 || c.viewBytes != 0 || e.view != nil || c.bytes != c.maxBytes {
		t.Fatal("view displaced a raw page")
	}
	c.drop("pressure")
	read()
	if c.viewBytes == 0 {
		t.Fatal("view not promoted after pressure eased")
	}
	c.evictExpired()
	if c.viewBytes != 0 || c.bytes != len(e.data) || c.entries["key"] != e {
		t.Fatal("reclaim did not drop just the view")
	}
	read()
	c.clear()
	if c.bytes != 0 || c.viewBytes != 0 || len(c.entries) != 0 || len(c.gen) != 0 {
		t.Fatal("clear retained data")
	}
}

func TestBrowseInvalidationDetachesAnOldFlight(t *testing.T) {
	for _, op := range []string{"clear", "drop"} {
		t.Run(op, func(t *testing.T) {
			c := newBrowseCache(t.TempDir())
			key := browseKey("demo", "viewer", "tracks", "a")
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			c.mu.Lock()
			old := c.start(key, func(context.Context) (browseData, error) {
				close(started)
				<-release
				return browseFixture("old"), nil
			})
			c.mu.Unlock()
			waitBrowse(t, started)
			if op == "clear" {
				c.clear()
			} else {
				c.drop(key)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			v, err := c.get(ctx, key, func(context.Context) (browseData, error) { return browseFixture("new"), nil })
			if err != nil || len(v.Lists) != 1 || v.Lists[0].Title != "new" {
				t.Fatalf("joined invalidated flight: %+v %v", v, err)
			}
			unblock()
			waitBrowse(t, old.done)
			if c.activeLoads != 0 || len(c.flights) != 0 || len(c.gen) != 0 {
				t.Fatal("retained a completed flight")
			}
			e := c.readDisk(key, time.Now())
			if e == nil || c.entries[key] == nil || !strings.Contains(string(e.data), "new") || !strings.Contains(string(c.entries[key].data), "new") {
				t.Fatal("old completion replaced fresh data")
			}
		})
	}
}

func TestBrowseInvalidationAtDiskPublication(t *testing.T) {
	c := newBrowseCache(t.TempDir())
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := &browseFlight{done: make(chan struct{})}
	c.flights["snapshot"] = old
	tmp := filepath.Join(c.dir, ".write-old")
	if err := os.WriteFile(tmp, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	c.clearMemory()
	c.flights["snapshot"] = &browseFlight{done: make(chan struct{})}
	if c.publishSnapshot(old, "snapshot.json", tmp) {
		t.Fatal("cleared writer published over its replacement")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "snapshot.json")); !os.IsNotExist(err) {
		t.Fatalf("file unexpectedly present: %v", err)
	}
}

func TestBrowseDetachedFlightsCountAgainstProviderLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache("")
		release := make(chan struct{})
		load := func(context.Context) (browseData, error) { <-release; return browseFixture("late"), nil }
		flights := make([]*browseFlight, 0, browseMaxLoads)
		for i := range browseMaxLoads {
			c.mu.Lock()
			f := c.start(strconv.Itoa(i), load)
			c.mu.Unlock()
			flights = append(flights, f)
			c.clear()
		}
		synctest.Wait()
		_, err := c.get(context.Background(), "another", load)
		close(release)
		for _, f := range flights {
			<-f.done
		}
		if !errors.Is(err, errBrowseBusy) || c.activeLoads != 0 || len(c.gen) != 0 || len(c.entries) != 0 {
			t.Fatalf("load cap %v: active=%d gen=%d", err, c.activeLoads, len(c.gen))
		}
		for i := range 1000 {
			c.drop(strconv.Itoa(i))
		}
		if len(c.gen) != 0 {
			t.Fatal("drop retains every historical key")
		}
	})
}

func TestBrowseReadBudgetIsCancellableAndPreloadYields(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache(t.TempDir())
		if cap(c.diskReads) != 2 {
			t.Fatal("foreground disk budget changed")
		}
		for range cap(c.diskReads) {
			c.diskReads <- struct{}{}
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := c.get(ctx, "blocked", func(context.Context) (browseData, error) {
				return browseData{}, fmt.Errorf("provider ran while queued for disk")
			})
			done <- err
		}()
		synctest.Wait()
		c.mu.Lock()
		c.pending = []browseDiskCandidate{{name: strings.Repeat("a", 64) + ".json", size: 50, at: c.now()}}
		pass := c.scheduleDiskPreload("other", c.now())
		c.mu.Unlock()
		synctest.Wait()
		select {
		case <-pass.done:
		default:
			t.Error("speculative work queued behind foreground reads")
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("queue cancellation: %v", err)
		}
		if len(c.reading) != 0 || len(c.flights) != 0 || len(c.diskReads) != cap(c.diskReads) {
			t.Fatal("cancelled caller changed outstanding work")
		}
		for range cap(c.diskReads) {
			<-c.diskReads
		}
	})
}

func TestBrowseOversizedPartialDoesNotFlushOtherEntries(t *testing.T) {
	c := newBrowseCache("")
	c.maxBytes = 1024
	c.insert("other", &browseEntry{data: []byte("{}"), at: c.now(), used: c.now()})
	partial := errors.New("partial")
	v, err := c.get(context.Background(), "prefix", func(context.Context) (browseData, error) {
		return browseFixture(strings.Repeat("x", 2048)), partial
	})
	if !errors.Is(err, partial) || len(v.Lists) != 1 || len(v.Lists[0].Title) != 2048 {
		t.Fatal("current caller did not receive the available prefix")
	}
	if c.entries["other"] == nil || c.bytes != 2 || c.entries["prefix"] == nil || c.entries["prefix"].data != nil {
		t.Fatalf("unrelated snapshot displaced: %d bytes", c.bytes)
	}
}

func TestBrowseReclaimKeepsPendingInvalidation(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replace), func(t *testing.T) {
			c := newBrowseCache(t.TempDir())
			key := browseKey("demo", "owner", "lists", "p")
			_, err := c.get(context.Background(), key, func(context.Context) (browseData, error) {
				return browseFixture("obsolete"), nil
			})
			if err != nil {
				t.Fatal(err)
			}

			c.diskMu.Lock()
			var once sync.Once
			release := func() { once.Do(c.diskMu.Unlock) }
			defer release()
			c.mu.Lock()
			f := c.start(key, func(context.Context) (browseData, error) {
				return browseData{}, providers.StatusError(403)
			})
			c.mu.Unlock()
			deadline := time.Now().Add(5 * time.Second)
			for {
				c.mu.Lock()
				stale := c.discarding[key] == f
				c.mu.Unlock()
				if stale {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("refresh did not block stale disk hits")
				}
				time.Sleep(time.Millisecond)
			}
			c.clearMemory()
			offline := errors.New("offline")
			v, err := c.get(context.Background(), key, func(context.Context) (browseData, error) {
				return browseData{}, offline
			})
			if !errors.Is(err, offline) || len(v.Lists) != 0 {
				t.Fatal("RAM-only clear exposed a revoked snapshot")
			}
			if replace {
				// Simulate a successor publishing first under diskMu.
				data, _ := json.Marshal(browseFixture("fresh"))
				c.writeDisk(key, data, c.now())
			}
			release()
			waitBrowse(t, f.done)
			if len(c.discarding) != 0 {
				t.Fatal("delete retained its tombstone")
			}
			e := c.readDisk(key, c.now())
			if replace {
				if e == nil || !strings.Contains(string(e.data), "fresh") {
					t.Fatal("an old deletion removed its successor")
				}
			} else if e != nil {
				t.Fatal("RAM clear cancelled disk deletion")
			}
		})
	}
}

func TestBrowseRetryReturnsLargerUncachedPrefix(t *testing.T) {
	c := newBrowseCache("")
	clock := cacheClock(c)
	c.maxBytes = 1024
	partial := errors.New("partial")
	n := 0
	load := func(context.Context) (browseData, error) {
		n++
		if n == 1 {
			return browseFixture("first"), partial
		}
		return browseFixture(strings.Repeat("x", 2048)), partial
	}
	_, _ = c.get(context.Background(), "prefix", load)
	clock.Add(int64(browseRetry + time.Second))
	v, err := c.get(context.Background(), "prefix", load)
	if !errors.Is(err, partial) || len(v.Lists) != 1 || len(v.Lists[0].Title) != 2048 {
		t.Fatal("retry lost the new partial page")
	}
	v, err = c.get(context.Background(), "prefix", load)
	if !errors.Is(err, partial) || len(v.Lists) != 1 || v.Lists[0].Title != "first" || n != 2 || c.bytes > 1024 {
		t.Fatal("bounded fallback was not retained during backoff")
	}
}

func TestBrowseDiskEnvelopeOutgrowsEntryLimit(t *testing.T) {
	c := newBrowseCache(t.TempDir())
	key := browseKey("demo", "viewer", "lists", "p")
	c.writeDisk(key, []byte("{}"), time.Now())
	base, _ := json.Marshal(browseFixture(""))
	page, _ := json.Marshal(browseFixture(strings.Repeat("a", browseEntryBytes-len(base))))
	if len(page) != browseEntryBytes || c.readDisk(key, c.now()) == nil {
		t.Fatal("bad fixture")
	}
	c.writeDisk(key, page, c.now())
	if c.readDisk(key, c.now()) != nil || len(c.diskIndex) != 0 {
		t.Fatal("oversize envelope left the older page visible")
	}
}

func TestBrowseQueuedReadCannotUndoClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache(t.TempDir())
		for range cap(c.diskReads) {
			c.diskReads <- struct{}{}
		}
		result := make(chan error, 1)
		go func() {
			_, err := c.get(context.Background(), "waiting", func(context.Context) (browseData, error) {
				t.Error("provider called for a request invalidated in the disk queue")
				return browseData{}, nil
			})
			result <- err
		}()
		synctest.Wait()
		c.clearMemory()
		<-c.diskReads
		if !errors.Is(<-result, errBrowseBusy) || len(c.entries) != 0 || len(c.reading) != 0 || len(c.diskReads) != cap(c.diskReads)-1 {
			t.Fatal("cleared request consumed a read slot or repopulated the cache")
		}
	})
}

// Compare the cost of delivering the same caller-owned metadata on a single
// runner. Unlike the small cross-version benchmark, include nested artist
// credits and mixed-width strings, and verify the caller can mutate a track.
func BenchmarkBrowseWarmMetadata100(b *testing.B) {
	page := browseData{Tracks: make([]browseTrack, 100)}
	for i := range page.Tracks {
		id := strconv.Itoa(i)
		page.Tracks[i] = browseTrack{
			Track: providers.Track{
				ID: id, CatalogID: "catalog-" + id, Title: "演出准备 / Track " + id, Album: "set " + id,
				Artist: "Artist " + id, Artists: []string{"Artist " + id, "Guest " + id},
				DurationMS: 182000 + int64(i), Provider: "demo", Key: "7B", BPM: 128.1,
				CoverURL: "https://example.invalid/cover/" + id,
			},
			Thumb: "https://example.invalid/thumb/" + id,
		}
	}
	data, err := json.Marshal(page)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("json", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := decodeBrowse(data)
			if err != nil || len(v.Tracks) != 100 || v.Tracks[0].Artists[1] != "Guest 0" {
				b.Fatal("incomplete metadata")
			}
			v.Tracks[0].Artists[1] = "changed"
		}
	})
	b.Run("warm", func(b *testing.B) {
		c := newBrowseCache("")
		c.insert("page", &browseEntry{data: data, at: c.now(), used: c.now()})
		load := func(context.Context) (browseData, error) {
			b.Error("unexpected upstream request")
			return browseData{}, errBrowseBusy
		}
		_, err := c.get(context.Background(), "page", load)
		if err != nil || c.entries["page"].view == nil {
			b.Fatal("view not promoted")
		}
		b.ReportAllocs()
		for b.Loop() {
			v, err := c.get(context.Background(), "page", load)
			if err != nil || len(v.Tracks) != 100 || v.Tracks[0].Artists[1] != "Guest 0" {
				b.Fatal("shared or incomplete metadata")
			}
			v.Tracks[0].Artists[1] = "changed"
		}
	})
}

func TestBrowseFailedDiscardDoesNotServeStaleFiles(t *testing.T) {
	c := newBrowseCache(t.TempDir())
	key := browseKey("demo", "viewer", "tracks", "p")
	data, _ := json.Marshal(browseFixture("obsolete"))
	c.writeDisk(key, data, c.now())
	// Exercise an unlink error even when CI runs the test as root.
	displaced := filepath.Join(c.dir, key+".json")
	saved := displaced + ".held"
	if err := os.Rename(displaced, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(displaced, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(displaced, "keep"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	c.drop(key)
	if err := os.Rename(displaced, displaced+".dir"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, displaced); err != nil {
		t.Fatal(err)
	}
	c.clearMemory()
	v, err := c.get(context.Background(), key, func(context.Context) (browseData, error) {
		return browseFixture("live"), nil
	})
	if err != nil || len(v.Lists) != 1 || v.Lists[0].Title != "live" {
		t.Fatal("read stale metadata after a failed unlink")
	}
}

func TestBrowseDiskFollowerAfterClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache(t.TempDir())
		key := browseKey("demo", "user", "lists", "")
		data, _ := json.Marshal(browseFixture("offline"))
		c.writeDisk(key, data, c.now())
		c.reading[key] = nil // old reader is blocked in flash I/O
		offline := func(context.Context) (browseData, error) { return browseData{}, errors.New("offline") }
		old := make(chan error, 1)
		go func() { _, err := c.get(context.Background(), key, offline); old <- err }()
		synctest.Wait()
		c.clearMemory()
		var got browseData
		var err error
		go func() { got, err = c.get(context.Background(), key, offline) }()
		synctest.Wait()
		c.mu.Lock()
		c.finishDiskRead(key, 0, 0, nil)
		c.mu.Unlock()
		synctest.Wait()
		if !errors.Is(<-old, errBrowseBusy) {
			t.Fatal("pre-clear follower restarted")
		}
		if err != nil || len(got.Lists) != 1 || got.Lists[0].Title != "offline" {
			t.Fatalf("post-clear follower missed disk snapshot: %+v, %v", got, err)
		}
	})
}

func TestBrowseDroppedFollowerDoesNotStartOldProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache(t.TempDir())
		key := browseKey("demo", "user", "lists", "")
		c.reading[key] = nil
		result := make(chan error, 1)
		go func() {
			_, err := c.get(context.Background(), key, func(context.Context) (browseData, error) {
				t.Error("invalidated follower started a new fetch")
				return browseFixture("old"), nil
			})
			result <- err
		}()
		synctest.Wait()
		c.drop(key)
		c.mu.Lock()
		c.finishDiskRead(key, 0, 0, nil)
		c.mu.Unlock()
		synctest.Wait()
		if !errors.Is(<-result, errBrowseBusy) || len(c.entries) != 0 || len(c.gen) != 0 {
			t.Fatal("dropped metadata returned")
		}
	})
}

func TestBrowseOverLimitRefreshForgetsCompleteSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBrowseCache(t.TempDir())
		key := browseKey("demo", "user", "tracks", "collection")
		ctx := context.Background()
		if _, err := c.get(ctx, key, func(context.Context) (browseData, error) { return browseFixture("old"), nil }); err != nil {
			t.Fatal(err)
		}
		if c.readDisk(key, c.now()) == nil {
			t.Fatal("expected initial snapshot")
		}
		time.Sleep(c.ttl + time.Second)
		calls := 0
		load := func(context.Context) (browseData, error) {
			calls++
			return browseData{}, fmt.Errorf("new page: %w", errBrowseTooLarge)
		}
		if _, err := c.get(ctx, key, load); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(browseRetry + time.Second)
		got, err := c.get(ctx, key, load)
		synctest.Wait()
		if !errors.Is(err, errBrowseTooLarge) || len(got.Lists) != 0 || calls != 1 || c.readDisk(key, c.now()) != nil {
			t.Fatalf("over-limit refresh retained stale data or retried too soon: %+v, %v, %d", got, err, calls)
		}
		time.Sleep(c.ttl)
		if _, err := c.get(ctx, key, func(context.Context) (browseData, error) { return browseFixture("new"), nil }); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBrowseCancelledColdSearchStartsNoWork(t *testing.T) {
	c := newBrowseCache("")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	_, err := c.get(ctx, "search", func(context.Context) (browseData, error) {
		calls.Add(1)
		return browseFixture("unused"), nil
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if !errors.Is(err, context.Canceled) || c.activeLoads != 0 || len(c.entries) != 0 || calls.Load() != 0 {
		t.Fatalf("cancelled search: err=%v loads=%d entries=%d calls=%d", err, c.activeLoads, len(c.entries), calls.Load())
	}
}
