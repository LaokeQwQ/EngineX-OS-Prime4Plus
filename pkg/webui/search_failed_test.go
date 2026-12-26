package webui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type failingSearch struct {
	*browseTestProvider
	err  error
	rows []providers.Track
}

func (p failingSearch) Search(context.Context, string) ([]providers.Track, error) {
	return p.rows, p.err
}

// A search the service did not answer (a slow line, a busy service, a login that ended)
// says so. An empty result would tell the DJ that the song is not there.
func TestAFailedSearchSaysSo(t *testing.T) {
	song := []providers.Track{{ID: "1", Title: "found", Provider: "spotify"}}
	for _, c := range []struct {
		name string
		p    failingSearch
		want string // of the only row; "" for none
	}{
		{"busy", failingSearch{err: providers.StatusError(503)}, "Search failed — search again"},
		{"too slow", failingSearch{err: context.DeadlineExceeded}, "Search failed — search again"},
		{"signed out", failingSearch{err: providers.StatusError(401)}, "Search failed (401) — sign in again"},
		{"no such song", failingSearch{}, ""},
		{"found, then cut", failingSearch{rows: song, err: errors.New("cut")}, "found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := searchServer(t, "spotify")
			s.sessions["a"] = &Session{ID: "a", Provider: "spotify", Ready: true, p: c.p}
			var got struct {
				Tracks struct {
					Items []struct {
						Title       string
						StreamReady bool
					}
				}
			}
			w := searchResponse(s, t.Context())
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
				t.Fatalf("HTTP %d: %v", w.Code, err)
			}
			var titles []string
			for _, r := range got.Tracks.Items {
				titles = append(titles, r.Title)
				if r.StreamReady != (r.Title == "found") {
					t.Errorf("%q: can be loaded: %v", r.Title, r.StreamReady)
				}
			}
			if strings.Join(titles, "|") != c.want {
				t.Errorf("rows %q, want %q", titles, c.want)
			}
		})
	}
}
