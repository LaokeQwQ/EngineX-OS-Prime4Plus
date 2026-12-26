package webui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The folders of a far server are still being read when the deck asks for the first page of
// its list, and are all known when it asks for the second: every row is there once.
func TestAGrowingServerListHasEveryRowOnce(t *testing.T) {
	open := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		at := r.URL.Path
		var rows []string
		switch strings.Count(strings.Trim(at, "/"), "/") {
		case 0:
			for i := range 6 {
				rows = append(rows, fmt.Sprintf("/music/%d/", i))
			}
		case 1:
			select {
			case <-open:
			case <-r.Context().Done():
				return
			}
			rows = []string{at + "In/"}
		default:
			rows = []string{at + "song.mp3"}
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, davXML(append([]string{at}, rows...)...))
	}))
	t.Cleanup(srv.Close)
	raw, _ := json.Marshal(nasFile{WebDAV: []savedServer{{Name: "Studio", URL: srv.URL + "/music/", Enabled: true}}})
	r := newWebDAVRig(t, string(raw), "sources=\nscope=\nomni_source=0\n")
	uiPost(t, r.gw.URL, "scope="+r.status(t).WebDAV[0].Scope)
	page := func(offset int) (titles []string, total int) {
		var v struct {
			Total int `json:"totalNumberOfItems"`
			Items []gwItem
		}
		tidalGet(t, r.gw.URL, fmt.Sprintf("/v1/users/1/playlists?limit=4&offset=%d", offset), 200, &v)
		for _, it := range v.Items {
			titles = append(titles, fmt.Sprint(it["title"]))
		}
		return titles, v.Total
	}
	got, total := page(0)
	close(open)
	time.Sleep(300 * time.Millisecond) // the walk comes to its end
	for len(got) < total {
		next, n := page(len(got))
		if len(next) == 0 || n != total {
			t.Fatalf("the list had %d rows, now %d", total, n)
		}
		got = append(got, next...)
	}
	if want := "Root|0|1|2|3|4|5"; strings.Join(got, "|") != want {
		t.Errorf("the pages together: %s, want %s", strings.Join(got, "|"), want)
	}
	if _, total = page(0); total != 13 {
		t.Errorf("opened again the list has %d rows, want 13", total)
	}
}
