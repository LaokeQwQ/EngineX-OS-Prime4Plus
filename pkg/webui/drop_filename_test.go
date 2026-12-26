package webui

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWiFiDropLongUnicodeCollision(t *testing.T) {
	media := t.TempDir()
	usb := filepath.Join(media, "USB")
	if err := os.MkdirAll(usb, 0755); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{MediaRoot: media, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer ui.Close()
	name := "Cafe\u0301 " + strings.Repeat("夜", 100) + ".flac"
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	for _, data := range []string{"original", "second"} {
		part, err := m.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/drop?drive=USB&playlist=Set", &body)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	ui.drop(w, r)
	if w.Code != 200 {
		t.Fatalf("UTF-8 upload failed: HTTP %d, %s", w.Code, w.Body.String())
	}
	dir := filepath.Join(usb, dropDir, "Set")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("copies: %v, %v", files, err)
	}
	have := map[string]string{}
	for _, e := range files {
		n := e.Name()
		if !strings.HasPrefix(n, "Café ") || !utf8.ValidString(n) || len(n) > 255 || !strings.HasSuffix(n, ".flac") {
			t.Fatalf("invalid published name: %q", n)
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		have[string(b)] = n
	}
	if have["original"] == "" || !strings.HasSuffix(have["second"], " (2).flac") {
		t.Fatalf("incorrect publication: %v", have)
	}
	if got := dropFileName("CON.mp3"); got != "_CON.mp3" {
		t.Fatalf("reserved Windows basename: %q", got)
	}
}
