package deemixclient

import (
	"os"
	"path/filepath"
	"testing"
)

// A restart or power cut mid-download left the NAS, cloud and tag-rewrite temporaries
// for good: Trim counts them against the cache budget and never evicts them.
// The same for the list of the songs (.sources.json), which is written under .credential-*
// first: TestAlongTheServiceIsKilled met one on a slow machine, 2026-12-26.
func TestRemoveStalePartsClearsEveryDownloaderTemporary(t *testing.T) {
	dir := t.TempDir()
	stale := []string{".part-123", ".part-am-1.flac", ".tmp-download-123", ".cloud-123.part", ".12345.flac.7.tag.tmp", ".credential-1032531865"}
	keep := []string{"12345.flac", "nas-0000.wav", ".sources.json", ".deemix-1-a.part"}
	for _, name := range append(append([]string{}, stale...), keep...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	(&Client{DownloadDir: dir}).RemoveStaleParts()
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s was left behind", name)
		}
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}
