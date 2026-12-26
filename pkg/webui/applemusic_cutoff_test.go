package webui

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// The progressive Apple Music answer has no length. A helper that dies part way
// must not end it as a complete response: Engine would keep a cut-off track.
func TestAppleMusicCutOffStreamBreaksTheDeckTransfer(t *testing.T) {
	var source bytes.Buffer
	if err := testaudio.FLAC(&source, testaudio.Song(2)); err != nil {
		t.Fatal(err)
	}
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
		case "/file":
			w.Header().Set("Content-Length", fmt.Sprint(source.Len()))
			_, _ = w.Write(source.Bytes()[:source.Len()/2])
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer j.Close()
	ui := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), AppleMusicHelperURL: helper.URL}, j)
	defer ui.Close()
	id := ui.tidal.addTrack(trackRef{track: providers.Track{ID: "cut-1", Provider: "applemusic", Title: "Cut", Artist: "Artist"}})
	srv := httptest.NewServer(ui)
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + fmt.Sprintf("/v1/stream/%d.flac", id))
	if err != nil {
		return // broken before the answer: a failed load too
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK && err == nil {
		t.Fatalf("a cut-off track arrived as a complete one: %d of %d bytes", len(body), source.Len())
	}
}
