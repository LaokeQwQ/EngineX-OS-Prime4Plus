package webui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBrowseClearedFlightDoesNotPersistLate(t *testing.T) {
	c := newBrowseCache(t.TempDir())
	key := browseKey("test", "user", "lists", "")
	// Simulate a slow flash writer. The flight is admitted to memory,
	// but is cleared before its turn to write a new disk snapshot.
	c.diskMu.Lock()
	c.mu.Lock()
	flight := c.start(key, func(context.Context) (browseData, error) { return browseData{}, nil })
	c.mu.Unlock()
	until := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		ready := c.entries[key] != nil
		c.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(until) {
			c.diskMu.Unlock()
			t.Fatal("flight not admitted")
		}
		time.Sleep(time.Millisecond)
	}
	c.clear()
	c.diskMu.Unlock()
	<-flight.done
	if _, err := os.Stat(filepath.Join(c.dir, key+".json")); !os.IsNotExist(err) {
		t.Fatalf("a cleared flight was persisted: %v", err)
	}
}
