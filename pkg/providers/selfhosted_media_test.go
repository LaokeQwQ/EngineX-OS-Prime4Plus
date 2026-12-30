package providers

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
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
			{"a page that says nothing of its kind", "", "\n<!DOCTYPE html><html>Sign in</html>"},
			{"a message as a file", "application/octet-stream", `{"error":"token expired"}`},
			{"plain words", "", "Access denied"},
			{"a binary answer", "application/octet-stream", "PK\x03\x04\x14\x00\x00\x00 and so on, no sound"},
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

// What a Subsonic server says in a document without a type is still what the DJ reads, and its other address is asked first.
func TestNASSubsonicErrorWithoutAType(t *testing.T) {
	asked := map[string]int{}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked[r.URL.Path]++
		body := `{"subsonic-response":{"status":"failed","error":{"code":40,"message":"Wrong username or password"}}}`
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r}, nil
	})}
	p := NewSelfHostedProvider(NASConfig{Protocol: "subsonic", URL: "https://nas.invalid", Enabled: true}, client)
	_, err := p.DownloadTrack(context.Background(), "track-1", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "Wrong username or password") || asked["/rest/download.view"] != 1 || asked["/rest/stream.view"] != 1 {
		t.Fatal(err, asked)
	}
}

// Sound of every kind is no text, also in its shortest form and with the strangest beginning.
func TestSoundIsNoText(t *testing.T) {
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(1)); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"WAV": testaudio.WAV(testaudio.Song(1)), "FLAC": flac.Bytes(), "AIFF": testaudio.AIFF(testaudio.Song(1), 44100, false),
		"MP3 without a tag": {0xff, 0xfb, 0x90, 0x64, 'a', 'a', 'a', 'a', 'a'}, "ADTS": {0xff, 0xf1, 0x50, 0x80, 'a', 'a', 'a', 'a'},
		"M4A": append([]byte{0, 0, 0, 0x20}, "ftypM4A "...), "ID3": []byte("ID3\x04 and so on"), "nothing": nil,
		"zeros": make([]byte, 512),
	} {
		if IsText(b[:min(512, len(b))]) {
			t.Error(name)
		}
	}
	for _, s := range []string{"x", "<html>", "Zugriff verweigert \u00fc", strings.Repeat("\u4e00", 171)[:512]} {
		if !IsText([]byte(s)) {
			t.Errorf("%.20q", s)
		}
	}
}
