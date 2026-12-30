package webui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func TestBrowseNegativeBackoffSurvivesReclaim(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		delay time.Duration
	}{
		{"offline", errors.New("offline"), browseRetry},
		{"over-limit", errBrowseTooLarge, browseTTL},
		{"revoked", providers.StatusError(401), browseRetry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newBrowseCache("")
			clock := cacheClock(c)
			calls := 0
			load := func(context.Context) (browseData, error) {
				calls++
				return browseData{}, tc.cause
			}
			read := func() {
				if _, err := c.get(context.Background(), "key", load); !errors.Is(err, tc.cause) {
					t.Fatalf("got %v, want %v", err, tc.cause)
				}
			}
			read()
			clock.Add(int64(tc.delay - time.Millisecond))
			c.evictExpired()
			read()
			if calls != 1 || c.bytes != 0 {
				t.Fatalf("reclaim broke negative backoff: calls=%d bytes=%d", calls, c.bytes)
			}
			clock.Add(int64(time.Millisecond))
			if n := c.evictExpired(); n != 1 {
				t.Fatalf("expired error retained, removed=%d", n)
			}
			read()
			if calls != 2 {
				t.Fatal("retry suppressed after backoff")
			}
		})
	}
}

func TestBrowseViewBudgetFollowsActivePages(t *testing.T) {
	c := newBrowseCache("")
	clock := cacheClock(c)
	raw, err := json.Marshal(browseFixture("snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := decodeBrowse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cost := v.cost(len(raw))
	c.maxBytes = 16 * cost // Exactly two views on either ARM ABI.
	seed := func(k string) {
		c.insert(k, &browseEntry{data: raw, at: c.now(), used: c.now()})
	}
	read := func(k string) {
		if _, err := c.get(context.Background(), k, func(context.Context) (browseData, error) { return browseData{}, errBrowseBusy }); err != nil {
			t.Fatal(err)
		}
	}
	seed("idle")
	seed("active")
	read("idle")
	read("active")
	clock.Add(int64(c.ttl / 2))
	seed("next")
	read("active")
	read("next")
	if c.entries["next"].view != nil || c.viewBytes != 2*cost {
		t.Fatal("a new page displaced recently used views")
	}
	clock.Add(int64(c.ttl/2 + time.Second))
	read("next")
	if len(c.entries) != 3 || c.entries["idle"].view != nil || c.entries["active"].view == nil || c.entries["next"].view == nil {
		t.Fatal("an idle view kept the new page decoding forever, or an active view was discarded")
	}
	if c.viewBytes != 2*cost || c.bytes != 3*len(raw)+2*cost {
		t.Fatalf("wrong view charge after replacement: views=%d total=%d", c.viewBytes, c.bytes)
	}
}

// Exercise the real gateway conversion, not just browseData.clone.
type browseDeliveryProvider struct {
	browseTestProvider
	err error
}

func (p *browseDeliveryProvider) Tracks(context.Context, string) ([]providers.Track, error) {
	p.tracks.Add(1)
	return []providers.Track{
		{Title: "one", Artists: []string{"A", "B"}, ThumbURL: "small", Preview: "preview", CoverURL: "art"},
		{Title: "two", Artists: []string{"C"}},
		{Title: "three"},
	}, p.err
}

func TestBrowseGatewayTracksPrivateOnPromotionHitAndPartialRetry(t *testing.T) {
	for _, cause := range []error{nil, errors.New("partial")} {
		g := &tidalGateway{s: &Server{}, browse: newBrowseCache("")}
		cacheClock(g.browse)
		p := &browseDeliveryProvider{err: cause}
		read := func() {
			tracks, err := g.browseTracks(context.Background(), "demo", "guest", p, "playlist")
			if !errors.Is(err, cause) || len(tracks) != 3 || tracks[0].Title != "one" || tracks[0].ThumbURL != "small" ||
				tracks[0].Preview != "preview" || tracks[0].CoverURL != "art" || strings.Join(tracks[0].Artists, "/") != "A/B" ||
				strings.Join(tracks[1].Artists, "/") != "C" || tracks[2].Artists != nil {
				t.Errorf("unexpected gateway metadata: %+v, %v", tracks, err)
				return
			}
			tracks[0].Artists[0] = "changed"
			tracks[0].Artists = append(tracks[0].Artists, "more")
			if tracks[1].Artists[0] != "C" {
				t.Error("artist append overwrote neighbour")
			}
			tracks[0], tracks[1] = tracks[1], tracks[0]
		}
		read()
		read()
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(read)
		}
		wg.Wait()
		read()
		if p.tracks.Load() != 1 {
			t.Fatal("hot or partial hit called provider again")
		}
	}
}

// Compare the previous copy-then-convert path to delivering one private
// provider slice directly. Both take the same cache lock and use the same page.
func BenchmarkBrowseWarmGatewayTracks100(b *testing.B) {
	page := browseData{Tracks: make([]browseTrack, 100)}
	for i := range page.Tracks {
		page.Tracks[i] = browseTrack{Track: providers.Track{Title: "曲目", Artists: []string{"artist", "guest"}}, Thumb: "small"}
	}
	raw, err := json.Marshal(page)
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	load := func(context.Context) (browseData, error) { return browseData{}, errBrowseBusy }
	for _, mode := range []string{"clone-then-convert", "direct"} {
		b.Run(mode, func(b *testing.B) {
			c := newBrowseCache("")
			cacheClock(c)
			c.insert("page", &browseEntry{data: raw, at: c.now(), used: c.now()})
			if _, err := c.get(ctx, "page", load); err != nil || c.entries["page"].view == nil {
				b.Fatal("view not promoted")
			}
			b.ReportAllocs()
			for b.Loop() {
				var tracks []providers.Track
				if mode == "clone-then-convert" {
					v, err := c.get(ctx, "page", load)
					if err != nil {
						b.Fatal(err)
					}
					tracks = make([]providers.Track, len(v.Tracks))
					for i, t := range v.Tracks {
						tracks[i] = t.Track
						tracks[i].ThumbURL, tracks[i].Preview = t.Thumb, t.PreviewURL
					}
				} else {
					v, err := c.read(ctx, "page", load)
					if err != nil {
						b.Fatal(err)
					}
					tracks = v.providerTracks()
				}
				if len(tracks) != 100 || tracks[0].Artists[1] != "guest" || tracks[0].ThumbURL != "small" {
					b.Fatal("bad track")
				}
				tracks[0].Artists[1] = "changed"
			}
		})
	}
}
