package webui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startBrowseWarm(c *browseCache) *browseWarmPass {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scheduleDiskPreload("", c.now())
}

func TestBrowseDiskPreloadIsBoundedAndKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	now := time.Now()
	savedAt := now.Add(-time.Minute)
	entries := []struct {
		key, title string
		age        time.Duration
	}{
		{browseKey("deezer", "owner", "lists", "old"), "old", 2 * time.Hour},
		{browseKey("deezer", "owner", "lists", "middle"), "middle", time.Hour},
		{browseKey("deezer", "owner", "lists", "new"), "new", 0},
	}
	for _, item := range entries {
		data, err := json.Marshal(browseFixture(item.title))
		if err != nil {
			t.Fatal(err)
		}
		c.writeDisk(item.key, data, savedAt)
		stamp := now.Add(-item.age)
		if err := os.Chtimes(filepath.Join(c.dir, item.key+".json"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	c = newBrowseCache(dir)
	c.maxBytes, c.maxEntries = 512, 2
	pass := startBrowseWarm(c)
	if pass == nil {
		t.Fatal("no snapshots indexed at startup")
	}
	waitBrowse(t, pass.done)
	if startBrowseWarm(c) != nil {
		t.Fatal("warm pass repeated")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) != 2 || c.bytes > c.maxBytes {
		t.Fatalf("preload bounds: entries=%d bytes=%d", len(c.entries), c.bytes)
	}
	for _, item := range entries[1:] {
		entry := c.entries[item.key]
		if entry == nil || !entry.disk {
			t.Fatalf("newest snapshot %q was not restored", item.title)
		}
		data, err := decodeBrowse(entry.data)
		if err != nil || len(data.Lists) != 1 || data.Lists[0].Title != item.title {
			t.Fatalf("restored %q snapshot: data=%+v err=%v", item.title, data, err)
		}
	}
	if c.entries[entries[0].key] != nil {
		t.Fatal("preload retained the oldest entry past the entry budget")
	}
}

func TestBrowseGetStartsDiskPreloadWithoutWaitingForRefresh(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	firstKey := browseKey("deezer", "owner", "lists", "first")
	secondKey := browseKey("deezer", "owner", "lists", "second")
	for key, title := range map[string]string{firstKey: "first", secondKey: "second"} {
		data, err := json.Marshal(browseFixture(title))
		if err != nil {
			t.Fatal(err)
		}
		c.writeDisk(key, data, time.Now())
	}

	c = newBrowseCache(dir)
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	got, err := c.get(context.Background(), firstKey, func(ctx context.Context) (browseData, error) {
		close(started)
		select {
		case <-release:
			return browseFixture("refreshed"), nil
		case <-ctx.Done():
			return browseData{}, ctx.Err()
		}
	})
	if err != nil || len(got.Lists) != 1 || got.Lists[0].Title != "first" {
		t.Fatalf("disk hit = %+v, %v", got, err)
	}
	waitBrowse(t, started)
	c.mu.Lock()
	pass := c.warm
	c.mu.Unlock()
	if pass != nil {
		waitBrowse(t, pass.done)
	}

	c.mu.Lock()
	second := c.entries[secondKey]
	c.mu.Unlock()
	if second == nil || !second.disk {
		t.Fatal("first browse did not warm the other disk snapshot while refresh was running")
	}

	flight := currentBrowseFlight(c, firstKey)
	if flight == nil {
		t.Fatal("refresh flight disappeared before it was captured")
	}
	close(release)
	waitBrowse(t, flight.done)
}

func TestBrowseDiskPreloadRejectsStaleOversizedIndexEntry(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	key := browseKey("deezer", "owner", "lists", "growing")
	initial, err := json.Marshal(browseFixture("small"))
	if err != nil {
		t.Fatal(err)
	}
	c.writeDisk(key, initial, time.Now())

	// Keep a stale indexed size below the limit while the replacement file's
	// raw envelope exceeds it. Its decoded payload would still fit in memory,
	// so an unbounded read would otherwise admit it.
	grown := browseFixture(strings.Repeat("x", 128))
	decoded, err := json.Marshal(grown)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	envelope, err := json.Marshal(browseDiskEntry{At: now, Data: grown})
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope) <= len(decoded) {
		t.Fatal("disk envelope unexpectedly has no overhead")
	}
	c = newBrowseCache(dir)
	c.maxBytes = len(decoded)
	if len(envelope) <= c.maxBytes {
		t.Fatal("fixture does not exceed the raw read budget")
	}
	if err := os.WriteFile(filepath.Join(c.dir, key+".json"), envelope, 0o600); err != nil {
		t.Fatal(err)
	}
	pass := startBrowseWarm(c)
	if pass == nil {
		t.Fatal("expected startup index")
	}
	waitBrowse(t, pass.done)

	c.mu.Lock()
	entry, used := c.entries[key], c.bytes
	c.mu.Unlock()
	if entry != nil || used != 0 {
		t.Fatalf("stale index admitted oversized raw entry: entry=%+v bytes=%d", entry, used)
	}
}

func TestBrowseDropSkipsPendingPreload(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	key := browseKey("deezer", "owner", "lists", "drop")
	data, err := json.Marshal(browseFixture("drop"))
	if err != nil {
		t.Fatal(err)
	}
	c.writeDisk(key, data, time.Now())
	c = newBrowseCache(dir)
	c.drop(key)
	pass := startBrowseWarm(c)
	if pass == nil {
		t.Fatal("expected startup index")
	}
	waitBrowse(t, pass.done)

	c.mu.Lock()
	entry := c.entries[key]
	c.mu.Unlock()
	if entry != nil {
		t.Fatal("dropped disk snapshot was restored by preload")
	}
}

func TestBrowseReclaimCancelsQueuedWarmPass(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	key := browseKey("deezer", "owner", "lists", "cold")
	payload, err := json.Marshal(browseFixture("cold"))
	if err != nil {
		t.Fatal(err)
	}
	c.writeDisk(key, payload, time.Now())
	for _, op := range []string{"clear", "evictExpired"} {
		t.Run(op, func(t *testing.T) {
			c := newBrowseCache(dir)
			if len(c.pending) != 1 {
				t.Fatal("missing startup candidate")
			}
			if op == "clear" {
				c.clearMemory()
			} else {
				c.evictExpired()
			}
			if pass := startBrowseWarm(c); pass != nil {
				waitBrowse(t, pass.done)
				t.Fatal("a memory reclaim allowed speculative refilling")
			}
			if c.readDisk(key, time.Now()) == nil {
				t.Fatal("memory reclaim removed the disk snapshot")
			}
		})
	}
}

func TestBrowseWarmPassHasIndependentFileBudget(t *testing.T) {
	dir := t.TempDir()
	c := newBrowseCache(dir)
	for i := range browseWarmFiles + 3 {
		key := browseKey("deezer", "owner", "lists", strconv.Itoa(i))
		c.writeDisk(key, []byte("{}"), time.Now())
	}
	c = newBrowseCache(dir)
	pass := startBrowseWarm(c)
	if pass == nil {
		t.Fatal("no warm pass")
	}
	waitBrowse(t, pass.done)
	if len(c.entries) != browseWarmFiles {
		t.Fatalf("warmed %d entries, want %d", len(c.entries), browseWarmFiles)
	}
}

func BenchmarkBrowseDiskPreload64(b *testing.B) {
	dir := b.TempDir()
	c := newBrowseCache(dir)
	for i := range browseEntries {
		key := browseKey("deezer", "owner", "lists", strconv.Itoa(i))
		data, err := json.Marshal(browseFixture("playlist-" + strconv.Itoa(i)))
		if err != nil {
			b.Fatal(err)
		}
		c.writeDisk(key, data, time.Now().Add(-time.Duration(i)*time.Millisecond))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		warm := newBrowseCache(dir)
		pass := startBrowseWarm(warm)
		if pass == nil {
			b.Fatal("nothing indexed")
		}
		<-pass.done
		if len(warm.entries) != browseWarmFiles {
			b.Fatalf("preloaded %d", len(warm.entries))
		}
	}
}
