package webui

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testShadowPolicy() shadowCopyPolicy { return shadowPolicy(context.Background()) }

func (p shadowCopyPolicy) with(ctx context.Context) context.Context {
	return context.WithValue(ctx, shadowCopyPolicyKey{}, p)
}

func (p shadowCopyPolicy) forCopies(s *Server) {
	sh := s.shadow
	sh.mu.Lock()
	defer sh.mu.Unlock()
	w := &sh.copyWorkers
	w.ctx = p.with(w.root())
}

func TestShadowRetryPolicyIsPerReceiver(t *testing.T) {
	first, second := &Server{shadow: newShadowState()}, &Server{shadow: newShadowState()}
	defer first.shadow.stopCopyWorkers()
	defer second.shadow.stopCopyWorkers()
	a, b := testShadowPolicy(), testShadowPolicy()
	a.tries, b.tries = 1, 2
	a.forCopies(first)
	ready := make(chan struct{})
	read := func(s *Server) <-chan shadowCopyPolicy {
		result := make(chan shadowCopyPolicy, 1)
		s.shadow.mu.Lock()
		s.shadow.runCopyWorker(time.Minute, func(ctx context.Context) {
			<-ready
			result <- shadowPolicy(ctx)
		})
		s.shadow.mu.Unlock()
		return result
	}
	one := read(first)
	b.forCopies(second)
	two := read(second)
	close(ready)
	if <-one != a || <-two != b || testShadowPolicy().tries != perfRetries {
		t.Fatal("analysis retry policy crossed receiver boundaries")
	}
}

// The receiver asks a source that says the analysis is coming (503) again, a few
// times, instead of loading the copy bare; a track without analysis (404) is not
// waited for.
func TestShadowFetchPerfWaitsForADelayedAnalysis(t *testing.T) {
	policy := testShadowPolicy()
	policy.wait, policy.tries = 10*time.Millisecond, 5
	ctx := policy.with(context.Background())
	valid := validTestEXPF(128)
	check := func(status int, always bool, want []byte, wantPending bool, wantCalls int) {
		t.Helper()
		var calls atomic.Int32
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if calls.Add(1) < 3 || always {
				http.Error(w, "analysing", status)
				return
			}
			w.Write(valid)
		}))
		defer peer.Close()
		b, pending := fetchPerfPending(ctx, peer.URL)
		if !bytes.Equal(b, want) || (b == nil) != (want == nil) || pending != wantPending || int(calls.Load()) != wantCalls {
			t.Fatalf("status %d, always %v: %d bytes pending %v after %d requests", status, always, len(b), pending, calls.Load())
		}
	}
	check(http.StatusServiceUnavailable, false, valid, false, 3)
	check(http.StatusNotFound, false, nil, false, 1)
	check(http.StatusServiceUnavailable, true, nil, true, policy.tries)
}

// The analysis file is read only as a regular file of its own directory.
func TestShadowRekordboxAnalysisNoLink(t *testing.T) {
	r := newRbxShadowSource(t)
	id := r.row(7)
	r.publish(t, id, 500)
	other := filepath.Join(t.TempDir(), "other.bin")
	os.Rename(rbxAnalysisPath(id), other)
	os.Symlink(other, rbxAnalysisPath(id))
	if _, err := rbxReadAnalysisFile(rbxAnalysisPath(id)); err == nil {
		t.Fatal("followed a link")
	}
	if _, err := rbxReadAnalysisFile(other); err == nil {
		t.Fatal("read outside the analysis directory")
	}
}

// Each /perf request has its own deadline inside the bounded retry: a source that
// does not answer stays pending rather than publishing bare audio for OfflineAnalyzer.
func TestShadowFetchPerfTimesOut(t *testing.T) {
	policy := testShadowPolicy()
	policy.wait, policy.tries, policy.requestTimeout = time.Millisecond, 2, 50*time.Millisecond
	release := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer peer.Close()
	defer close(release)
	start := time.Now()
	if b, pending := fetchPerfPending(policy.with(context.Background()), peer.URL); b != nil || !pending || time.Since(start) > time.Second {
		t.Fatalf("slow /perf: %q pending %v after %v", b, pending, time.Since(start))
	}
}

// Once the source said 503, a timeout (or a broken connection) is no answer: the
// copy stays unpublished, it does not fall back to Engine's analysis.
func TestShadowFetchPerf503ThenTimeoutStaysPending(t *testing.T) {
	policy := testShadowPolicy()
	policy.wait, policy.tries, policy.requestTimeout = time.Millisecond, 3, 50*time.Millisecond
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "analysing", http.StatusServiceUnavailable)
			return
		}
		<-r.Context().Done() // never answers in time
	}))
	defer peer.Close()
	if b, pending := fetchPerfPending(policy.with(context.Background()), peer.URL); b != nil || !pending || int(calls.Load()) != policy.tries {
		t.Fatalf("503 then timeouts: %q pending %v after %d requests", b, pending, calls.Load())
	}
}

// A cached rekordbox Link audio file gets a new sidecar path for each edited
// analysis generation, without downloading the audio again.
func TestShadowPerfGenRefreshesWithoutDownload(t *testing.T) {
	var mu sync.Mutex
	initial := validTestEXPF(124)
	audio, perf := 0, initial
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/peer/decks/1/audio":
			audio++
			_, _ = w.Write([]byte("AUDIO"))
		case "/peer/decks/1/perf":
			if perf == nil || r.URL.Query().Get("format") == "native" {
				http.Error(w, "not analysed", http.StatusNotFound)
				return
			}
			_, _ = w.Write(perf)
		}
	}))
	defer src.Close()
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	u, _ := url.Parse(src.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	p := peerDeck{deckState: deckState{Deck: 1, Key: "k1", Ext: ".m4a", Name: "Song.m4a"}, ip: "127.0.0.1"}
	key := "peer:k1"
	s.shadow.mu.Lock()
	p.at = time.Now()
	s.shadow.peerDecks[1] = p
	s.shadow.mu.Unlock()
	first := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, d := range s.shadowComposeLegacy("", time.Now()) {
			if d.Path != "" {
				first = d.Path
			}
		}
		if first != "" {
			break
		}
	}
	if first == "" {
		t.Fatal("no initial shadow copy")
	}
	if got, err := os.ReadFile(first + ".perf"); err != nil || !bytes.Equal(got, initial) {
		t.Fatalf("initial perf mismatch: %v %d bytes", err, len(got))
	}
	inPeerCache := regexp.MustCompile(`/shadow-v3/peer-[0-9a-f]{1,16}/[^/]+$`)
	for i, want := range [][]byte{validTestEXPF(128), validTestEXPF(132)} {
		mu.Lock()
		perf = want
		mu.Unlock()
		p.PerfGen = "g" + strconv.Itoa(i+1)
		s.shadow.mu.Lock()
		p.at = time.Now()
		s.shadow.peerDecks[1] = p
		s.shadow.mu.Unlock()
		old := first
		first = ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			for _, d := range s.shadowComposeLegacy("", time.Now()) {
				if d.Path != "" && d.Path != old {
					first = d.Path
				}
			}
			if first != "" {
				break
			}
		}
		if first == "" {
			t.Fatal("no refreshed shadow copy")
		}
		got, _ := os.ReadFile(first + ".perf")
		body, _ := os.ReadFile(first)
		if !bytes.Equal(got, want) || string(body) != "AUDIO" || !inPeerCache.MatchString(filepath.ToSlash(first)) {
			t.Fatalf("refreshed copy %s: perf %q audio %q", first, got, body)
		}
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatal("old shadow copy remains")
		}
		s.shadow.mu.Lock()
		gen := s.shadow.copyGens[key]
		s.shadow.mu.Unlock()
		mu.Lock()
		n := audio
		mu.Unlock()
		if gen != p.PerfGen || n != 1 {
			t.Fatalf("generation %q, audio downloads %d", gen, n)
		}
	}
}
