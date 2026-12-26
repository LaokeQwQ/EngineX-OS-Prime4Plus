package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
)

func TestInternalCacheLimitFollowsTheDisk(t *testing.T) {
	for disk, want := range map[int64]int64{
		0:        3 << 30, // size unknown
		64 << 20: 512 << 20,
		4 << 30:  512 << 20,
		8 << 30:  1 << 30,
		21 << 30: 21 << 27,
		64 << 30: 3 << 30,
	} {
		if got := internalCacheLimit(disk); got != want {
			t.Errorf("disk %d: limit %d, want %d", disk, got, want)
		}
	}
	if got := diskSize(t.TempDir()); got <= 0 {
		t.Errorf("disk size = %d", got)
	}
}

// Room is given back with no save of our own to set it off.
func TestCacheIsTrimmedOnATimer(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "1.flac")
	if err := os.WriteFile(old, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, when, when); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		keepCacheTrimmed(ctx, &deemixclient.Client{DownloadDir: dir, MaxCache: 1}, 10*time.Millisecond, time.Minute)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(old); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the timer never trimmed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}
