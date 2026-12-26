package webui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// A server's WAV or AIFF on disk was not found again after a restart, so it was
// downloaded again (and was unavailable with the server off).
func TestSavedNASFileOfAnyFormatIsFoundAfterARestart(t *testing.T) {
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(1)); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".wav", ".aiff", ".aac", ".flac"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "nas-0123"+ext)
			data := []byte("RIFF....WAVE some audio")
			if ext == ".flac" {
				data = flac.Bytes()
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			track := providers.Track{ID: "/music/set" + ext, Provider: "webdav"}
			start := func() *Jobs {
				j := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: dir}})
				t.Cleanup(j.Close)
				j.nasRoot = "root-1"
				return j
			}
			start().putFile(trackKey(track), fetched{track, &deemixclient.Download{Path: path}})
			got := start().File(track)
			if got == "" {
				t.Fatalf("saved %s file not found after a restart", ext)
			}
			if st, err := os.Stat(got); err != nil || st.Size() != int64(len(data)) {
				t.Fatalf("found %q: %v", got, err)
			}
		})
	}
}
