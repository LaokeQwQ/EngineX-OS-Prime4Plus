package providers

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

type slowLine struct{ wait time.Duration }

func (l slowLine) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case <-r.Context().Done():
	case <-time.After(l.wait):
	}
	return nil, errors.New("lookup: i/o timeout")
}

// #570: Deezer's two lists of a DJ's playlists were asked one after the other; without internet a page waited twice.
func TestDeezerAsksForBothListsAtOnce(t *testing.T) {
	const wait = 400 * time.Millisecond
	arl := make([]byte, 192)
	for i := range arl {
		arl[i] = 'a'
	}
	d := &Deezer{BaseURL: "https://api.invalid", GatewayURL: "https://gw.invalid", UserID: "7", ARL: string(arl), HTTP: &http.Client{Transport: slowLine{wait}}}
	start := time.Now()
	lists, err := d.Playlists(t.Context())
	if took := time.Since(start); err == nil || len(lists) != 0 || took < wait || took >= 2*wait {
		t.Fatalf("%d lists, %v after %s: want one wait of %s", len(lists), err, took.Round(time.Millisecond), wait)
	}
}
