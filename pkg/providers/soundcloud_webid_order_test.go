package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Two overlapping refreshes: the one that STARTED later carries the newer ID and wins, whichever finishes first (#392).
func TestSoundCloudWebClientIDLatestStartedRefreshWinsInEitherCompletionOrder(t *testing.T) {
	for _, firstDone := range []bool{false, true} {
		name := "later_request_completes_first"
		if firstDone {
			name = "earlier_request_completes_first"
		}
		t.Run(name, func(t *testing.T) {
			site := "https://" + name + ".invalid"
			oldID := strings.Repeat("a", 32)
			newID := strings.Repeat("b", 32)
			scWebMu.Lock()
			scWebIDs[site] = scWebIDEntry{id: "aged", fetchedAt: time.Now().Add(-48 * time.Hour)}
			scWebMu.Unlock()
			defer func() { scWebMu.Lock(); delete(scWebIDs, site); scWebMu.Unlock() }()
			var pages atomic.Int32
			arrived := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			allow := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			done := [2]chan string{make(chan string, 1), make(chan string, 1)}
			tr := webID392Transport(func(r *http.Request) (*http.Response, error) {
				var body string
				switch r.URL.Path {
				case "/":
					body = fmt.Sprintf("<script src=\"%s/%d.js\"></script>", site, pages.Add(1))
				case "/1.js":
					close(arrived[0])
					<-allow[0]
					body = "client_id:\"" + oldID + "\""
				case "/2.js":
					close(arrived[1])
					<-allow[1]
					body = "client_id:\"" + newID + "\""
				default:
					return nil, fmt.Errorf("unexpected path")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})
			sc := &SoundCloud{SiteURL: site, HTTP: &http.Client{Transport: tr}}
			for i := 0; i < 2; i++ {
				go func(i int) {
					v, err := sc.webClientID(context.Background(), true)
					if err != nil {
						v = "error"
					}
					done[i] <- v
				}(i)
				<-arrived[i]
			}
			first := 1
			if firstDone {
				first = 0
			}
			close(allow[first])
			<-done[first]
			close(allow[1-first])
			<-done[1-first]
			v, e := sc.webClientID(context.Background(), false)
			if e != nil || v != newID {
				t.Errorf("cache retained older script value: %v; error=%v", v == oldID, e)
			}
		})
	}
}

// A newer refresh that fails must neither block nor erase an older refresh's success (#392).
func TestSoundCloudWebClientIDFailedNewerRefreshKeepsOlderSuccess(t *testing.T) {
	const site = "https://newer-fails.invalid"
	oldID := strings.Repeat("a", 32)
	scWebMu.Lock()
	scWebIDs[site] = scWebIDEntry{id: "aged", fetchedAt: time.Now().Add(-48 * time.Hour)}
	scWebMu.Unlock()
	defer func() { scWebMu.Lock(); delete(scWebIDs, site); scWebMu.Unlock() }()
	var pages atomic.Int32
	arrived := make(chan struct{})
	allow := make(chan struct{})
	tr := webID392Transport(func(r *http.Request) (*http.Response, error) {
		code, body := 200, ""
		switch r.URL.Path {
		case "/":
			if pages.Add(1) == 1 {
				body = "<script src=\"" + site + "/1.js\"></script>"
			} else {
				code = 503
			}
		case "/1.js":
			close(arrived)
			<-allow
			body = "client_id:\"" + oldID + "\""
		default:
			return nil, fmt.Errorf("unexpected path")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	sc := &SoundCloud{SiteURL: site, HTTP: &http.Client{Transport: tr}}
	done := make(chan string, 1)
	go func() { v, _ := sc.webClientID(context.Background(), true); done <- v }()
	<-arrived
	if _, err := sc.webClientID(context.Background(), true); err == nil {
		t.Fatal("the failed newer refresh must report its error")
	}
	close(allow)
	if v := <-done; v != oldID {
		t.Fatalf("older success lost: %q", v)
	}
	if v, err := sc.webClientID(context.Background(), false); err != nil || v != oldID {
		t.Fatalf("cache = %q, %v; want the older success", v, err)
	}
}
