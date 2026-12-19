package webui

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Count the root scans, including the ones that would enumerate aliases, during
// actual publication. All fixture files live inside a private temporary cache.
func TestRekordboxCachePublicationScale(t *testing.T) {
	oldDir, oldScan, oldMin := rbxAnalysisDir, rbxScanCache, rbxAnalysisCacheMinFree
	t.Cleanup(func() { rbxAnalysisDir, rbxScanCache, rbxAnalysisCacheMinFree = oldDir, oldScan, oldMin })
	rbxAnalysisCacheMinFree = 0
	for _, n := range []int{8, 16} {
		rbxAnalysisDir = t.TempDir()
		scans, visited := 0, 0
		rbxScanCache = func(dir string) ([]*rbxCacheGroup, int64, error) {
			groups, total, err := oldScan(dir)
			scans++
			for _, g := range groups {
				visited += len(g.paths)
			}
			return groups, total, err
		}
		for id := 1; id <= n; id++ {
			a := rbxAnalysis(analysedRbxLink{}, uint32(id))
			track := rekordbox.Track{ID: uint32(id), Path: fmt.Sprintf("/Music/%d.flac", id), SampleRate: 48000, SampleCount: 3 * 48000, Duration: 3, BPM: 120}
			rbxStoreAnalysis(int64(id), track, a, rbxFingerprint{}, true, false)
			if !rbxAnalysisReady(int64(id)) {
				t.Fatalf("did not publish track %d", id)
			}
			if !rbxWriteCache(filepath.Join(rbxAnalysisDir, "names", "1234", fmt.Sprintf("%d.flac", id)), []byte(fmt.Sprint(id))) {
				t.Fatal("index write failed")
			}
		}
		t.Logf("tracks=%d analysis+alias publications=%d scans=%d existing paths revisited=%d", n, 2*n, scans, visited)
		if scans != 1 || visited != 0 {
			t.Errorf("under-budget publish path rescanned existing tracks/aliases")
		}
	}
}
