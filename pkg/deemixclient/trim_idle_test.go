package deemixclient

import (
	"testing"
	"time"
)

// The timer must not take a track that was just saved or loaded: it may be on its
// way to a deck and not open yet.
func TestTrimIdleLeavesWhatWasJustUsed(t *testing.T) {
	dir := t.TempDir()
	stale := cacheFile(t, dir, "1.flac", time.Hour)
	saved := cacheFile(t, dir, "2.flac", time.Minute)
	loaded := cacheFile(t, dir, "3.flac", time.Hour)
	ahead := cacheFile(t, dir, "4.flac", -time.Hour) // the deck's clock went back since
	c := &Client{DownloadDir: dir, MaxCache: 1}
	c.MarkUsed(loaded)
	c.TrimIdle(10 * time.Minute)
	wantFiles(t, []string{saved, loaded}, []string{stale, ahead})
}
