//go:build linux

package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type slowCover struct{ jpg []byte }

func (c slowCover) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case <-time.After(900 * time.Millisecond):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: int64(len(c.jpg)), Body: io.NopCloser(bytes.NewReader(c.jpg)), Request: r}, nil
}

// The song takes a second to come and its cover almost as long. The deck gets both after a second, not after two: the cover is fetched
// beside the song and not behind it.
func TestTheCoverComesBesideTheSong(t *testing.T) {
	file := filepath.Join(t.TempDir(), "one.wav")
	writeSilentWAV(t, file, 4)
	song, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/one.wav") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(song)))
		_, _ = w.Write(song[:len(song)/2])
		_ = http.NewResponseController(w).Flush()
		time.Sleep(time.Second)
		_, _ = w.Write(song[len(song)/2:])
	}))
	defer line.Close()
	client, dir, root := artClient.Transport, rbxAnalysisDir, shadowDataRoot
	artClient.Transport, rbxAnalysisDir, shadowDataRoot = slowCover{[]byte("\xff\xd8\xff\xe0 a picture")}, t.TempDir(), t.TempDir()
	t.Cleanup(func() { artClient.Transport, rbxAnalysisDir, shadowDataRoot = client, dir, root })
	lib := filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "stm.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), AllowLossy: true}})
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), StreamDir: jobs.p.Deemix.DownloadDir}, jobs)
	t.Cleanup(func() { s.Close(); jobs.Close() })
	server := providers.NewSelfHostedProvider(providers.NASConfig{Protocol: "webdav", URL: line.URL + "/music", Enabled: true}, line.Client())
	jobs.mu.Lock()
	jobs.selfHosted = func() *providers.SelfHostedProvider { return server }
	jobs.nasUnknown = false // a unit that has read its list of servers
	jobs.mu.Unlock()
	gw := httptest.NewServer(s.tidal.mux)
	defer gw.Close()
	id := s.tidal.addTrack(trackRef{track: providers.Track{ID: "/music/one.wav", Title: "one", Artist: "Mara", Provider: "webdav", DurationMS: 4000, CoverURL: "https://img.example/one.jpg"}})
	start := time.Now()
	resp, err := http.Get(gw.URL + "/v1/tracks/" + strconv.FormatInt(id, 10) + "/playbackinfopostpaywall/v4")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	took := time.Since(start)
	if resp.StatusCode != 200 || took < 900*time.Millisecond || took > 1700*time.Millisecond {
		t.Fatalf("%d after %v", resp.StatusCode, took)
	}
	if !s.tidal.coverStaged(id) {
		t.Fatal("the answer went out without the cover")
	}
}
