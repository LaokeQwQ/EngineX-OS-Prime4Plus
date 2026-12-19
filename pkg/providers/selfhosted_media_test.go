package providers

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// A second deck's Link download uses the same cache as the local deck. A
// proxy's sign-in page, API error or empty response must not replace the song.
func TestNASBadMediaPreservesCachedTrack(t *testing.T) {
	audio := testaudio.WAV(testaudio.Song(1))
	for _, server := range []struct{ proto, id string }{
		{"webdav", "/music/record.wav"},
		{"plex", "/library/parts/1/record.wav"},
		{"subsonic", "track-1"},
	} {
		for _, bad := range []struct{ name, mime, body string }{
			{"login", "Text/HTML; charset=utf-8", "<html>Sign in</html>"},
			{"json", "application/problem+json", `{"status":503}`},
			{"xml", "application/xml", "<Error>Unavailable</Error>"},
			{"empty", "audio/wav", ""},
		} {
			t.Run(server.proto+"/"+bad.name, func(t *testing.T) {
				dir := t.TempDir()
				typ, body := "audio/wav", audio
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}, "Content-Disposition": {"attachment; filename=record.wav"}}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1, Request: r}, nil
				})}
				p := NewSelfHostedProvider(NASConfig{Protocol: server.proto, URL: "https://nas.invalid/", Enabled: true}, client)
				file, err := p.DownloadTrack(context.Background(), server.id, dir)
				if err != nil {
					t.Fatal(err)
				}
				typ, body = bad.mime, []byte(bad.body)
				if path, err := p.DownloadTrackLimited(context.Background(), server.id, dir, 1<<20); err == nil || path != "" {
					t.Errorf("second fetch accepted non-media response: path returned=%v, err=%v", path != "", err)
				}
				if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, audio) {
					t.Errorf("cached WAV changed: got %d bytes, want %d (err=%v)", len(got), len(audio), err)
				}
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
					t.Errorf("unexpected cache files: %v, err=%v", entries, err)
				}
			})
		}
	}
}

func TestNASSubsonicHTMLTriesRawAudio(t *testing.T) {
	audio := testaudio.WAV(testaudio.Song(1))
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		typ, body := "text/html", []byte("<html>Sign in</html>")
		if r.URL.Path == "/rest/stream.view" && r.URL.Query().Get("format") == "raw" {
			typ, body = "application/octet-stream", audio
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}, "Content-Disposition": {"attachment; filename=record.wav"}}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1, Request: r}, nil
	})}
	p := NewSelfHostedProvider(NASConfig{Protocol: "subsonic", URL: "https://nas.invalid", Enabled: true}, client)
	file, err := p.DownloadTrack(context.Background(), "track-1", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, audio) {
		t.Fatalf("did not use raw stream: got %d bytes, err=%v", len(got), err)
	}
}
