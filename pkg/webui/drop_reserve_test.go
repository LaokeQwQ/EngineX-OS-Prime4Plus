package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type dropGatedReader struct {
	io.Reader
	started chan<- struct{}
	ready   <-chan struct{}
	once    sync.Once
}

func (r *dropGatedReader) Read(b []byte) (int, error) {
	r.once.Do(func() {
		r.started <- struct{}{}
		<-r.ready
	})
	return r.Reader.Read(b)
}

func mountDropVolume(t *testing.T, size string) (string, string) {
	t.Helper()
	media := t.TempDir()
	drive := filepath.Join(media, "USB")
	if err := os.Mkdir(drive, 0755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", drive, "tmpfs", 0, "size="+size); err != nil {
		t.Fatalf("mount temporary drop volume: %v", err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(drive, 0); err != nil {
			t.Errorf("unmount temporary drop volume: %v", err)
		}
	})
	return media, drive
}

func fillDropVolume(t *testing.T, drive string, headroom int64) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(drive, "fill"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	for {
		free, _, _, err := freeSpace(drive)
		if err != nil {
			t.Fatal(err)
		}
		if free <= dropReserve+headroom {
			return
		}
		want := free - (dropReserve + headroom)
		if want > int64(len(buf)) {
			want = int64(len(buf))
		}
		if _, err := f.Write(buf[:want]); err != nil {
			t.Fatal(err)
		}
	}
}

func assertDropPartialsGone(t *testing.T, root string) {
	t.Helper()
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && filepath.Ext(entry.Name()) == ".part" {
			t.Errorf("temporary upload left at %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func serveDropUpload(t *testing.T, ui *Server, req *http.Request) (int, dropResult) {
	t.Helper()
	res := httptest.NewRecorder()
	ui.ServeHTTP(res, req)
	var result dropResult
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return res.Code, result
}

func TestWiFiDropReserveUnknownLength400(t *testing.T) {
	media, drive := mountDropVolume(t, "384m")
	fillDropVolume(t, drive, 32<<20)
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()

	// The unknown-length request is smaller than the old 64 MiB recheck
	// interval. The old handler therefore accepts it after the first sample,
	// even though the upload consumes the reserve. The fixed handler checks
	// each allocation on the destination volume and returns 507.
	req := dropUploadRequest(t, "USB", "Set", "audio.wav", bytes.Repeat([]byte("x"), 63<<20))
	code, result := serveDropUpload(t, ui, req)
	if code != http.StatusInsufficientStorage || len(result.Saved) != 0 {
		t.Fatalf("response=%d %+v", code, result)
	}
	assertDropPartialsGone(t, drive)
}

func TestWiFiDropReserveAcrossFolders400(t *testing.T) {
	media, drive := mountDropVolume(t, "384m")
	fillDropVolume(t, drive, 48<<20)
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()

	started, ready := make(chan struct{}, 2), make(chan struct{})
	results := make(chan int, 2)
	for i, playlist := range []string{"Play A", "Play B"} {
		i, playlist := i, playlist
		go func() {
			body := bytes.Repeat([]byte{byte('A' + i)}, 32<<20)
			req := dropUploadRequest(t, "USB", playlist, "audio.wav", body)
			req.Body = io.NopCloser(&dropGatedReader{Reader: req.Body, started: started, ready: ready})
			res := httptest.NewRecorder()
			ui.ServeHTTP(res, req)
			results <- res.Code
		}()
	}
	<-started
	<-started
	close(ready)
	kept, refused := 0, 0
	for range 2 {
		select {
		case code := <-results:
			switch code {
			case http.StatusOK:
				kept++
			case http.StatusInsufficientStorage:
				refused++
			default:
				t.Fatalf("unexpected upload status %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("upload did not finish")
		}
	}
	if kept > 1 || refused == 0 {
		t.Fatalf("kept=%d refused=%d", kept, refused)
	}
	assertDropPartialsGone(t, drive)
}

func TestWiFiDropRejectsIncompletePartWithoutDraining(t *testing.T) {
	media, drive := mountDropVolume(t, "384m")
	fillDropVolume(t, drive, 0)
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()

	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	mw := multipart.NewWriter(pw)
	req := httptest.NewRequest("POST", "/api/drop?drive=USB", pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer c")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); ui.ServeHTTP(w, req) }()
	writerStopped := make(chan error, 1)
	go func() {
		part, err := mw.CreateFormFile("file", "incomplete.flac")
		if err == nil {
			_, err = part.Write(bytes.Repeat([]byte("x"), 1<<16))
		}
		writerStopped <- err
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler waited for the rest of a rejected file")
	}
	if w.Code != http.StatusInsufficientStorage {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	select {
	case err := <-writerStopped:
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("writer error = %v, want closed pipe", err)
		}
	case <-time.After(time.Second):
		t.Fatal("handler returned without closing the rejected request body")
	}
	assertDropPartialsGone(t, drive)
}
