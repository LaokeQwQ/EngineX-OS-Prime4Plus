package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func dropUploadRequest(t *testing.T, drive, playlist, name string, payload []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/drop?drive="+url.QueryEscape(drive)+"&playlist="+url.QueryEscape(playlist), bytes.NewReader(body.Bytes()))
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer c")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// Exercise the public upload path. Every response must point to that
// request's payload and the pre-existing song must survive.
func TestWiFiDropConcurrentPublication399(t *testing.T) {
	media := t.TempDir()
	drive := filepath.Join(media, "USB")
	if err := os.Mkdir(drive, 0755); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(drive, "Wi-Fi Drop", "Set")
	if err := os.MkdirAll(set, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(set, "track.wav"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	defer ui.Close()

	const writers = 32
	type result struct {
		name, payload string
		status        int
		err           error
	}
	results := make(chan result, writers)
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(writers)
	for i := range writers {
		i := i
		go func() {
			payload := fmt.Sprintf("audio-%d", i)
			ready.Done()
			<-start
			req := dropUploadRequest(t, "USB", "Set", "track.wav", []byte(payload))
			res := httptest.NewRecorder()
			ui.ServeHTTP(res, req)
			var response dropResult
			err := json.NewDecoder(res.Body).Decode(&response)
			if err != nil {
				results <- result{status: res.Code, err: err}
				return
			}
			if len(response.Saved) != 1 {
				results <- result{status: res.Code, err: fmt.Errorf("response saved %d files: %+v", len(response.Saved), response)}
				return
			}
			results <- result{name: filepath.Base(response.Saved[0]), payload: payload, status: res.Code}
		}()
	}
	ready.Wait()
	close(start)

	names := map[string]bool{"track.wav": true}
	for range writers {
		r := <-results
		if r.err != nil || r.status != http.StatusOK || names[r.name] {
			t.Errorf("duplicate/failed publication: name=%q status=%d err=%v", r.name, r.status, r.err)
			continue
		}
		names[r.name] = true
		b, err := os.ReadFile(filepath.Join(drive, "Wi-Fi Drop", "Set", r.name))
		if err != nil || string(b) != r.payload {
			t.Errorf("%s = %q, %v; want %q", r.name, b, err, r.payload)
		}
	}
	if b, err := os.ReadFile(filepath.Join(set, "track.wav")); err != nil || string(b) != "original" {
		t.Fatalf("existing song changed: %q %v", b, err)
	}
}
