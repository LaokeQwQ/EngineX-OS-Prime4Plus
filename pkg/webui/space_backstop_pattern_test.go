package webui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloudCacheEvictionPatternsStayInSync(t *testing.T) {
	if !evictableStreamRE.MatchString("cloud-" + strings.Repeat("a", 64) + ".flac") {
		t.Fatal("space backstop does not evict cloud audio")
	}

	root := filepath.Join("..", "..")
	goPattern := `cloud-[0-9a-f]{64}\.(flac|mp3|ogg|m4a|aac|wav|aif|aiff|alac)`
	pythonPattern := `cloud-[0-9a-f]{64}[.](flac|mp3|ogg|m4a|aac|wav|aif|aiff|alac)`
	for _, tc := range []struct {
		path    string
		pattern string
	}{
		{filepath.Join("pkg", "deemixclient", "fetch.go"), goPattern},
		{filepath.Join("pkg", "webui", "space_backstop.go"), goPattern},
		{filepath.Join("tools", "az01-packer", "az01_packer.py"), pythonPattern},
		{filepath.Join("tools", "az01-packer", "build-data-bundle.py"), pythonPattern},
	} {
		data, err := os.ReadFile(filepath.Join(root, tc.path))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), tc.pattern) {
			t.Errorf("%s is missing the cloud eviction pattern", tc.path)
		}
	}

	cloudFiles, err := os.ReadFile(filepath.Join(root, "pkg", "providers", "cloud_files.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".flac", ".mp3", ".ogg", ".m4a", ".aac", ".wav", ".aif", ".aiff", ".alac"} {
		if !strings.Contains(string(cloudFiles), fmt.Sprintf("%q", ext)) {
			t.Errorf("cloud_files.go is missing cloud extension %s", ext)
		}
	}
}
