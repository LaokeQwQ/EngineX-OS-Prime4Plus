package webui

import (
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// #508: a Turn Off or a restart during a Wi-Fi Drop upload stops stream-sync. The half-written temporary file must
// not stay on the DJ's drive (nothing ever removed it), and the upload must not hold the stop up to its deadline.
func TestWiFiDropStoppedByShutdownLeavesNothing(t *testing.T) {
	media := t.TempDir()
	usb := filepath.Join(media, "USB 1")
	if err := os.MkdirAll(usb, 0o755); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()
	srv := httptest.NewServer(ui)
	defer srv.Close()

	body, client := io.Pipe()
	form := multipart.NewWriter(client)
	req, err := http.NewRequest("POST", srv.URL+"/api/drop?drive=USB+1", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer c")
	req.Header.Set("Content-Type", form.FormDataContentType())
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if resp, err := srv.Client().Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	go func() { // the first 2 MiB of a long file, and no end
		if part, err := form.CreateFormFile("file", "long.wav"); err == nil {
			part.Write(make([]byte, 2<<20))
		}
	}()
	defer func() {
		client.CloseWithError(io.ErrClosedPipe)
		<-answered
	}()

	onDrive := func() []string {
		found, _ := filepath.Glob(filepath.Join(usb, "*", "*", ".wifi-drop-*.part"))
		return found
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if found := onDrive(); len(found) == 1 {
			if st, err := os.Stat(found[0]); err == nil && st.Size() > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the upload never reached the drive")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Config.Shutdown(ctx); err != nil {
		t.Errorf("the upload held the server's stop: %v", err)
	}
	if left := onDrive(); len(left) != 0 {
		t.Errorf("left on the drive after the stop: %v", left)
	}
}
