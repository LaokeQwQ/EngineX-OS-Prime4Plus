package webui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func rbxEditedManifestFixture(t *testing.T) (url, out string, editPtr *atomic.Uint32) {
	t.Helper()
	paths := map[uint32]string{1: "/Users/dj/Music/x.m4a"}
	e := newRbxEnv(t, paths)
	if err := os.WriteFile(filepath.Join(e.share, "x.m4a"), testfixture.AACWithPriming(), 0o644); err != nil {
		t.Fatal(err)
	}
	old := rbxAnalysisDir
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(func() { rbxAnalysisDir = old })
	t.Cleanup(rbxAnalysisJobs.Wait)
	base := analysedRbxLink{fakeRbxLink{paths}}
	edit := new(atomic.Uint32)
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) {
		if n := edit.Load(); n != 0 {
			return rbxEditedLink{base, n}, nil
		}
		return base, nil
	}
	ids, _ := e.trackIDs(t, "Tracks")
	rbxAnalysisJobs.Wait()
	id := ids["First"]
	url = fmt.Sprintf("/v1/tracks/%d/playbackinfopostpaywall", id)
	tidalGet(t, e.base, url, 200, nil)
	return e.base + url, rbxAnalysisPath(id), edit
}

func rbxRequestManifest(url string) <-chan error {
	done := make(chan error, 1)
	go func() {
		resp, err := http.Get(url)
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
		}
		done <- err
	}()
	return done
}

func rbxReadFixture(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A cached manifest must keep playing even if browsing owns either lock.
// A skipped refresh must not consume the source fingerprint.
func TestRekordboxCacheBusyDoesNotBlockEditedManifest(t *testing.T) {
	url, out, edit := rbxEditedManifestFixture(t)
	read := func(p string) []byte { t.Helper(); return rbxReadFixture(t, p) }
	for i, lock := range []sync.Locker{&rbxCacheMu, &rbxSession} {
		prev, stamp := read(out), read(out+".source")
		edit.Store(uint32(600 + i*50))
		lock.Lock()
		done := rbxRequestManifest(url)
		select {
		case err := <-done:
			lock.Unlock()
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(750 * time.Millisecond):
			lock.Unlock()
			<-done
			t.Fatalf("cached manifest waited for busy lock %d", i)
		}
		if !bytes.Equal(stamp, read(out+".source")) || !bytes.Equal(prev, read(out)) {
			t.Fatalf("busy lock %d consumed the pending edit", i)
		}
		if err := <-rbxRequestManifest(url); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(stamp, read(out+".source")) || bytes.Equal(prev, read(out)) {
			t.Fatalf("edit %d never retried", i)
		}
	}
}
