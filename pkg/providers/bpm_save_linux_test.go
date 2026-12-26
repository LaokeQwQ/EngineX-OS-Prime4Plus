package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// replacements counts how often a file in path's directory was written anew from now on. SaveJSON writes a new file with its own name
// and renames it over path; inotify would merge the renames, which all have one name.
func replacements(t *testing.T, path string) func() int {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if _, err := syscall.InotifyAddWatch(fd, filepath.Dir(path), syscall.IN_CREATE); err != nil {
		t.Fatal(err)
	}
	total := 0
	return func() int {
		var buf [64 << 10]byte
		for {
			n, err := syscall.Read(fd, buf[:])
			if n <= 0 || err != nil {
				return total
			}
			for at := 0; at < n; {
				e := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[at]))
				if strings.HasPrefix(string(buf[at+syscall.SizeofInotifyEvent:at+syscall.SizeofInotifyEvent+int(e.Len)]), ".credential-") {
					total++
				}
				at += syscall.SizeofInotifyEvent + int(e.Len)
			}
		}
	}
}

// The maintainer, 2026-12-22: the longer it plays, the laggier it gets. The tempo cache holds up to 20,000 tracks and was marshalled,
// synced and renamed once for every track a list's lookup answered: 40 writes and 7 s of a deck core for one new page of a full cache.
func TestAListsTemposAreOneWrite(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var content []string
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			content = append(content, fmt.Sprintf(`{"href":"https://open.spotify.com/track/%s","tempo":124,"key":7,"mode":1}`, id))
		}
		io.WriteString(w, `{"content":[`+strings.Join(content, ",")+`]}`)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "bpm.json")
	b := &BPMStore{Path: path, ReccoURL: srv.URL}
	writes := replacements(t, path)
	var page []Track
	for i := range 40 {
		page = append(page, Track{ID: fmt.Sprintf("sp%02d", i), Provider: "spotify"})
	}
	b.batch(context.Background(), page)
	if n := writes(); n != 1 {
		t.Fatalf("a page of 40 tempos wrote the cache %d times", n)
	}

	// Answers that come one by one right after are not written one by one, and none is lost.
	for i := range 10 {
		if err := b.Put(Track{ID: fmt.Sprint(i), Provider: "deezer"}, BPMInfo{BPM: 120}); err != nil {
			t.Fatal(err)
		}
	}
	b.Put(page[0], BPMInfo{BPM: 124, Key: "9B"}) // what is already known is no news
	if n := writes(); n > 1 {
		t.Fatalf("10 single answers wrote the cache %d more times", n-1)
	}
	b.Close()
	if n := writes(); n > 2 {
		t.Fatalf("closing wrote %d times in all", n)
	}
	again := &BPMStore{Path: path}
	list := []Track{{ID: "9", Provider: "deezer"}, {ID: "sp39", Provider: "spotify"}}
	again.Apply(list)
	if list[0].BPM != 120 || list[1].BPM != 124 {
		t.Fatalf("after Close: %+v", list)
	}
}
