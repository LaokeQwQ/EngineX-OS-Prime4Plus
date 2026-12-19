package webui

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRekordboxCacheWritesBelowBudgetDoNotRescan(t *testing.T) {
	oldDir, oldScan := rbxAnalysisDir, rbxScanCache
	defer func() { rbxAnalysisDir, rbxScanCache = oldDir, oldScan }()
	for _, n := range []int{8, 16} {
		rbxAnalysisDir = t.TempDir()
		scans := 0
		rbxScanCache = func(dir string) ([]*rbxCacheGroup, int64, error) {
			scans++
			return oldScan(dir)
		}
		for i := 1; i <= n; i++ {
			if !rbxWriteCache(filepath.Join(rbxAnalysisDir, fmt.Sprintf("%d.cover", i)), []byte("cover")) {
				t.Fatal("cache write failed")
			}
		}
		if scans != 1 {
			t.Errorf("%d writes called the scanner %d times, want one", n, scans)
		}
	}
}

func TestRekordboxPlaybackTouchDoesNotWaitForPublisher(t *testing.T) {
	done := make(chan struct{})
	rbxCacheMu.Lock()
	go func() { rbxTouchAnalysis(1); close(done) }()
	defer func() {
		rbxCacheMu.Unlock()
		<-done
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Error("playback touch is blocked by cache publisher")
	}
}

// Force conservative reservations to hit the ceiling while actual disk usage
// is low. Hold the real fallback scanner; neither the triggering HTTP request
// nor another load may wait for it. After the scan the edit can be published.
func TestRekordboxCacheLoadWhileMaintenancePaused(t *testing.T) {
	url, out, edit := rbxEditedManifestFixture(t)
	prev := rbxReadFixture(t, out+".source")
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	old := rbxScanCache
	t.Cleanup(func() { unblock(); rbxAnalysisJobs.Wait(); rbxScanCache = old })
	rbxCacheMu.Lock()
	rbxCacheUsageBytes = rbxAnalysisCacheBudget
	rbxScanCache = func(dir string) ([]*rbxCacheGroup, int64, error) {
		close(started)
		<-release
		return old(dir)
	}
	rbxCacheMu.Unlock()
	edit.Store(800)
	first := rbxRequestManifest(url)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		unblock()
		<-first
		t.Fatal("expected maintenance scan")
	}
	for i, done := range []<-chan error{first, rbxRequestManifest(url)} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(750 * time.Millisecond):
			unblock()
			<-done
			t.Fatalf("manifest %d waited for scan", i)
		}
	}
	if !bytes.Equal(prev, rbxReadFixture(t, out+".source")) {
		t.Fatal("busy scan consumed edit")
	}
	unblock()
	rbxAnalysisJobs.Wait()
	if err := <-rbxRequestManifest(url); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(prev, rbxReadFixture(t, out+".source")) {
		t.Fatal("cache-hit-only session did not retry after maintenance")
	}
}
