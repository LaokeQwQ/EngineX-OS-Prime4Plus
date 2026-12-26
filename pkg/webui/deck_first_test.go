package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// A deck's LOAD goes before the Stems and offline downloads in the downloader's row, also when its track is in that row already.
func TestALoadGoesBeforeTheStemsDownloads(t *testing.T) {
	dir := t.TempDir()
	flac := append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 34)...)
	copy(flac[18:], "\x0a\xc4\x42\xf0\x00\x86\x99\x80") // 44.1 kHz, stereo, 16 bit, 200 s
	var mu sync.Mutex
	jobs, done, asked := map[string]string{}, map[string]bool{}, []string{} // job -> track
	queue := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.Method == "POST" && len(parts) == 2:
			var q struct {
				URL   string `json:"url"`
				First bool   `json:"first"`
			}
			json.NewDecoder(r.Body).Decode(&q)
			track := filepath.Base(q.URL)
			jobs["job"+track] = track
			asked = append(asked, fmt.Sprintf("%s first=%t", track, q.First))
			fmt.Fprintf(w, `{"id":"job%s","state":"downloading"}`, track)
		case r.Method == "POST" && len(parts) == 4 && parts[3] == "first":
			asked = append(asked, jobs[parts[2]]+" moved up")
			w.Write([]byte(`{}`))
		default:
			track := jobs[parts[2]]
			if !done[track] {
				fmt.Fprintf(w, `{"id":"%s","state":"downloading"}`, parts[2])
				return
			}
			os.WriteFile(filepath.Join(dir, track+".flac"), flac, 0o600)
			fmt.Fprintf(w, `{"id":"%s","state":"completed","path":"%s.flac"}`, parts[2], track)
		}
	}))
	defer queue.Close()
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := filepath.Base(r.URL.Path)
		fmt.Fprintf(w, `{"id":%s,"title":"Song %s","artist":{"name":"A"},"duration":200,"readable":true}`, id, id)
	}))
	defer catalog.Close()
	j := NewJobs(Pipeline{
		Guard:   resourceguard.New(resourceguard.Config{Disabled: true}),
		Catalog: &providers.Deezer{BaseURL: catalog.URL},
		Deemix:  &deemixclient.Client{BaseURL: queue.URL, QueuePath: "/api/queue", DownloadDir: dir, AllowLossy: true, PollInterval: 5 * time.Millisecond},
	})
	defer j.Close()
	fetch := func(ctx context.Context, id string) chan error {
		c := make(chan error, 1)
		go func() {
			_, err := j.FetchNoImport(ctx, providers.Track{Provider: "deezer", ID: id, Title: "Song " + id, Artist: "A", DurationMS: 200000})
			c <- err
		}()
		return c
	}
	saw := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			mu.Lock()
			got := strings.Join(asked, ", ")
			mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the downloader was asked: %s; want: %s", got, want)
			}
		}
	}
	stems := fetch(t.Context(), "11")
	saw("11 first=false")
	load := fetch(forDeck(t.Context()), "12")
	saw("11 first=false, 12 first=true")
	same := fetch(forDeck(t.Context()), "11") // LOAD on the track whose Stems were asked for
	saw("11 first=false, 12 first=true, 11 moved up")
	again := fetch(forDeck(t.Context()), "11")
	mu.Lock()
	done["11"], done["12"] = true, true
	mu.Unlock()
	for _, c := range []chan error{stems, load, same, again} {
		if err := <-c; err != nil {
			t.Fatal(err)
		}
	}
	saw("11 first=false, 12 first=true, 11 moved up")
}
