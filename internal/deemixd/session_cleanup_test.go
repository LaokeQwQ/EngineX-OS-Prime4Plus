package deemixd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/deezer"
)

func TestStartEmbeddedCleansOwnAndDotPartFilesOnStartup(t *testing.T) {
	dir := t.TempDir()
	state := t.TempDir()
	removeFiles := []string{
		".deemix-12345-abc123.part",
		".part-987654321",
	}
	keepFiles := []string{
		"12345.flac",
		".unrelated.part",
		".deemix-README.part",
	}
	for _, name := range append(append([]string(nil), removeFiles...), keepFiles...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := StartEmbedded("127.0.0.1:0", state, dir)
	if err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	defer srv.Shutdown(context.Background())

	for _, name := range removeFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale partial %s still exists: %v", name, err)
		}
	}
	for _, name := range keepFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("unrelated file %s was removed: %v", name, err)
		}
	}
}

func TestDaemonCachedSessionReusesPerARLAndResetsOnShutdown(t *testing.T) {
	d := newDaemon(context.Background(), t.TempDir(), t.TempDir())
	var logins atomic.Int32
	d.login = func(ctx context.Context, arl string) (*deezer.Session, error) {
		logins.Add(1)
		return &deezer.Session{UserID: arl}, nil
	}

	s1, reused1, err := d.cachedSession(context.Background(), "arl-one")
	if err != nil || reused1 || s1 == nil || logins.Load() != 1 {
		t.Fatalf("first login: s=%v reused=%v err=%v logins=%d", s1, reused1, err, logins.Load())
	}
	s2, reused2, err := d.cachedSession(context.Background(), "arl-one")
	if err != nil || !reused2 || s2 != s1 || logins.Load() != 1 {
		t.Fatalf("cached hit: s=%v reused=%v err=%v logins=%d", s2, reused2, err, logins.Load())
	}
	// Changing ARL invalidates the old session and logs in again.
	s3, reused3, err := d.cachedSession(context.Background(), "arl-two")
	if err != nil || reused3 || s3 == s1 || logins.Load() != 2 {
		t.Fatalf("arl change: s=%v reused=%v err=%v logins=%d", s3, reused3, err, logins.Load())
	}
	// Explicit invalidation forces re-login for the same ARL.
	d.invalidateSession(s3)
	s4, reused4, err := d.cachedSession(context.Background(), "arl-two")
	if err != nil || reused4 || s4 == s3 || logins.Load() != 3 {
		t.Fatalf("after invalidate: s=%v reused=%v err=%v logins=%d", s4, reused4, err, logins.Load())
	}
	d.reset()
	if d.activeAllocations() {
		t.Fatal("reset did not clear cached session")
	}
}

func TestDaemonCachedSessionCoalescesConcurrentColdLogins(t *testing.T) {
	d := newDaemon(context.Background(), t.TempDir(), t.TempDir())
	var logins atomic.Int32
	gate := make(chan struct{})
	d.login = func(ctx context.Context, arl string) (*deezer.Session, error) {
		logins.Add(1)
		<-gate
		return &deezer.Session{UserID: arl}, nil
	}

	const n = 4
	sessions := make([]*deezer.Session, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sessions[idx], _, errs[idx] = d.cachedSession(context.Background(), "cold-arl")
		}(i)
	}
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if logins.Load() != 1 {
		t.Fatalf("concurrent cold logins = %d, want 1", logins.Load())
	}
	for i := range n {
		if errs[i] != nil || sessions[i] == nil || sessions[i] != sessions[0] {
			t.Fatalf("worker %d: s=%v err=%v (want shared %v)", i, sessions[i], errs[i], sessions[0])
		}
	}
}

func TestRunCancellationWhileWaitingForSemaphore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := newDaemon(ctx, t.TempDir(), t.TempDir())
	d.mu.Lock()
	d.ensureActiveLocked()
	d.jobs["job1"] = job{ID: "job1", State: "downloading"}
	sem := d.sem
	d.mu.Unlock()

	// Hold all semaphore slots so job1 blocks waiting for one.
	for range cap(sem) {
		sem <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run("job1", "123", deezer.DownloadOptions{}, sem)
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("queued job did not abort when daemon context canceled")
	}
	for range cap(sem) {
		<-sem
	}

	d.mu.Lock()
	j := d.jobs["job1"]
	d.mu.Unlock()
	if j.State != "error" {
		t.Fatalf("canceled queued job state = %q, want error", j.State)
	}
}
