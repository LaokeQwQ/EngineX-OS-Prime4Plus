package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A power cut or a pulled drive during an upload leaves a hidden part on the DJ's drive. The next upload to that drive removes it, wherever
// it lies, and nothing else: no part that still arrives, no file of the DJ's.
func TestWiFiDropRemovesWhatAPowerCutLeft(t *testing.T) {
	media := t.TempDir()
	usb := filepath.Join(media, "USB 1")
	old := time.Now().Add(-time.Hour)
	file := func(rel string, at time.Time) string {
		t.Helper()
		path := filepath.Join(usb, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("half a song"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	gone := []string{file("Wi-Fi Drop/Friday/.wifi-drop-123.part", old), file("Wi-Fi Drop/Wi-Fi Drop/.wifi-drop-9.part", old)}
	stay := []string{file("Wi-Fi Drop/Friday/.wifi-drop-new.part", time.Now()), file("Wi-Fi Drop/Friday/song.mp3", old), file("Wi-Fi Drop/Friday/.hidden.part", old),
		file(".wifi-drop-1.part", old), file("Music/.wifi-drop-2.part", old), file("Wi-Fi Drop/Friday/.wifi-drop-mine.part", old)}
	dropRunning.Store(stay[len(stay)-1], true)
	defer dropRunning.Delete(stay[len(stay)-1])
	if err := os.Symlink(filepath.Join(usb, "Music"), filepath.Join(usb, "Wi-Fi Drop", "link")); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()
	send := func() {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, _ := form.CreateFormFile("file", "new.mp3")
		part.Write([]byte("ID3 a song"))
		form.Close()
		r := httptest.NewRequest("POST", "/api/drop?drive=USB+1&playlist=Saturday", &body)
		r.Header.Set("Authorization", "Bearer c")
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	send()
	for _, path := range gone {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", path, err)
		}
	}
	for _, path := range stay {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s is gone (%v)", path, err)
		}
	}
	// The second song of the same evening does not look through the drive again.
	again := file("Wi-Fi Drop/Friday/.wifi-drop-later.part", old)
	send()
	if _, err := os.Lstat(again); err != nil {
		t.Error("the drive was looked through for every song")
	}
}

// The console page goes out packed to a browser that can unpack it, and as it is to every other.
func TestConsolePageIsPacked(t *testing.T) {
	ui := New(Config{AccessToken: "c", StateDir: t.TempDir()}, nil)
	defer ui.Close()
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	get := func(accept string, signedIn bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		if signedIn {
			r.Header.Set("Authorization", "Bearer c")
		}
		if accept != "" {
			r.Header.Set("Accept-Encoding", accept)
		}
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, r)
		return w
	}
	w := get("gzip, deflate, br", true)
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" || w.Body.Len() > len(page)*2/5 {
		t.Fatalf("%v, %d bytes of %d", w.Header(), w.Body.Len(), len(page))
	}
	z, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(z); err != nil || !bytes.Equal(got, page) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	if w := get("", true); w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), page) {
		t.Fatalf("%v, %d bytes", w.Header(), w.Body.Len())
	}
	if w := get("gzip", false); w.Header().Get("Content-Encoding") != "" || bytes.Contains(w.Body.Bytes(), []byte("bcToggle")) {
		t.Fatal("somebody who has not signed in got the console")
	}
}
