package webui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type failOnceImporter struct{ calls atomic.Int32 }

func (f *failOnceImporter) Import(context.Context, analyzer.Import) (int64, error) {
	if f.calls.Add(1) == 1 {
		return 0, errors.New("the library is busy")
	}
	return 7, nil
}

func TestFailedImportIsTriedAgainOnTheNextLoad(t *testing.T) {
	var audio bytes.Buffer
	if err := testaudio.FLAC(&audio, testaudio.Song(8)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "123.flac"), audio.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	library := &failOnceImporter{}
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}, Library: library})
	defer j.Close()
	track := providers.Track{ID: "123", Provider: "deezer", Title: "T", Artist: "A"}
	load := func(want string) {
		t.Helper()
		if _, err := j.Fetch(context.Background(), "s", track, false); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			if jobs := j.List(); len(jobs) > 0 && jobs[0].State == want {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("newest job is not %s: %+v (imports: %d)", want, jobs, library.calls.Load())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	load("error")
	// The mark is dropped after the job's state is set.
	waitFor(t, "the failed import's mark to be dropped", func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return len(j.queued) == 0
	})
	load("done")
	if n := library.calls.Load(); n != 2 {
		t.Fatalf("imports = %d, want 2", n)
	}
}
