package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

type listDecks struct {
	a, b  *Server
	stick string
	uuid  string
	ids   []int64 // the rekordbox rows of the stick's library
	ask   func(req rbListRequest) (int, []bridge.ListWave)
}

// listLinkedDecks is deck A with a rekordbox stick and deck B whose hook asks about the rows of A's list.
func listLinkedDecks(t *testing.T, through func(http.Handler) http.Handler) listDecks {
	t.Helper()
	a, b, stick, _ := linkedDecks(t, through)
	dir := filepath.Join(stick, "Engine Library", "Database2")
	uuid, _, err := rbstate.ReadBrowseHeader(filepath.Join(dir, rbstate.BrowseIndexName))
	if err != nil {
		t.Fatal(err)
	}
	table, err := os.ReadFile(filepath.Join(dir, rbstate.BrowseIndexName))
	if err != nil {
		t.Fatal(err)
	}
	d := listDecks{a: a, b: b, stick: stick, uuid: uuid}
	for _, line := range strings.Split(string(table), "\n") {
		if f := strings.Split(line, "\t"); f[0] == "T" {
			id, _ := strconv.ParseInt(f[1], 10, 64)
			d.ids = append(d.ids, id)
		}
	}
	if len(d.ids) < 2 {
		t.Fatalf("%d rekordbox rows", len(d.ids))
	}
	sock := b.cfg.RekordboxOnDemandSock
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	d.ask = func(req rbListRequest) (int, []bridge.ListWave) {
		t.Helper()
		body, _ := json.Marshal(req)
		resp, err := client.Post("http://unix"+RekordboxListWavesRoute, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			return resp.StatusCode, nil
		}
		waves, ok := parseListWaves(out)
		if !ok {
			t.Fatalf("answer %.40q, %d bytes", out, len(out))
		}
		return resp.StatusCode, waves
	}
	return d
}

func states(w []bridge.ListWave) (out string) {
	for _, v := range w {
		out += fmt.Sprintf("[row %d state %d]", v.ID, v.State)
	}
	return out
}

func (d listDecks) request(ids ...int64) rbListRequest {
	return rbListRequest{DB: "net://" + strings.ToUpper(linkFileOwner) + "/STICK/Engine Library/Database2/m.db", UUID: d.uuid, Epoch: "1-1", IDs: ids}
}

func stickFiles(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		if !e.IsDir() {
			fmt.Fprintf(&out, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
		} else {
			fmt.Fprintf(&out, "%s/\n", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A linked deck's list gets, for each rekordbox row, the picture the deck with the stick draws itself; it is asked for
// once, and nothing is written to the stick.
func TestLinkedDecksListGetsTheStickDecksPictures(t *testing.T) {
	d := listLinkedDecks(t, nil)
	before := stickFiles(t, d.stick)
	want, err := d.a.rbOnDemandBuilder().ListWaves(t.Context(), d.stick, d.uuid, d.ids[:1], nil)
	if err != nil || want[0].State != bridge.ListWavePicture {
		t.Fatalf("deck A's own: %v %s", err, states(want))
	}
	status, got := d.ask(d.request(d.ids[0]))
	if status != http.StatusOK || len(got) != 1 || got[0].ID != d.ids[0] || got[0].State != bridge.ListWavePicture || !bytes.Equal(got[0].Raw, want[0].Raw) {
		t.Fatalf("status %d, %s", status, states(got))
	}
	// Kept: no second question over the link.
	asked := d.b.rbLinkPeerHTTPCount.Load()
	if status, got = d.ask(d.request(d.ids[0])); status != http.StatusOK || !bytes.Equal(got[0].Raw, want[0].Raw) || d.b.rbLinkPeerHTTPCount.Load() != asked {
		t.Fatalf("second time: status %d, %d questions more", status, d.b.rbLinkPeerHTTPCount.Load()-asked)
	}
	// A row that is not rekordbox's has no picture, and several rows are one question.
	status, got = d.ask(d.request(d.ids[1], 999999))
	if status != http.StatusOK || got[0].State != bridge.ListWavePicture || got[1].State != bridge.ListWaveNone {
		t.Fatalf("status %d, %s", status, states(got))
	}
	if d.b.rbLinkPeerHTTPCount.Load() != asked+1 {
		t.Fatalf("%d questions for two rows", d.b.rbLinkPeerHTTPCount.Load()-asked)
	}
	// Engine opened the library again: asked anew.
	asked = d.b.rbLinkPeerHTTPCount.Load()
	again := d.request(d.ids[0])
	again.Epoch = "1-2"
	if status, got = d.ask(again); status != http.StatusOK || got[0].State != bridge.ListWavePicture || d.b.rbLinkPeerHTTPCount.Load() != asked+1 {
		t.Fatalf("after a new open: status %d, %d questions", status, d.b.rbLinkPeerHTTPCount.Load()-asked)
	}
	// Another library than the one on the stick gets nothing of it.
	other := d.request(d.ids[0])
	other.UUID = "7f3c2a10-0000-4000-8000-000000000999"
	if status, got = d.ask(other); status != http.StatusNotFound {
		t.Fatalf("another library: status %d, %s", status, states(got))
	}
	if after := stickFiles(t, d.stick); after != before {
		t.Fatalf("the stick changed:\n%s\nbefore:\n%s", after, before)
	}
}

// The stick pulled from the other deck: no picture, and nothing of another stick.
func TestLinkedDecksListAfterTheStickIsPulled(t *testing.T) {
	d := listLinkedDecks(t, nil)
	if err := os.Rename(d.stick, filepath.Join(t.TempDir(), "pulled")); err != nil {
		t.Fatal(err)
	}
	if status, got := d.ask(d.request(d.ids[0])); status != http.StatusNotFound {
		t.Fatalf("status %d, %s", status, states(got))
	}
}

// A drive whose DJ switched rekordbox off gives no list picture, as it gives no analysis.
func TestLinkedDecksListOfADriveSwitchedOff(t *testing.T) {
	d := listLinkedDecks(t, nil)
	if err := os.Mkdir(filepath.Join(d.stick, "ENGINEX-RB-OFF"), 0o700); err != nil {
		t.Fatal(err)
	}
	if status, got := d.ask(d.request(d.ids[0])); status != http.StatusNotFound {
		t.Fatalf("status %d, %s", status, states(got))
	}
}

// While the deck with the stick loads a track, no list picture is read from the stick.
func TestListPicturesWaitForALoad(t *testing.T) {
	d := listLinkedDecks(t, nil)
	done := d.a.noteRBLoad()
	status, got := d.ask(d.request(d.ids[0]))
	// "Later", as a row's state or as the whole answer.
	if status == http.StatusOK && got[0].State != bridge.ListWaveLater || status != http.StatusOK && status != http.StatusTooManyRequests {
		t.Fatalf("during a load: status %d, %s", status, states(got))
	}
	done()
	time.Sleep(rbListPeerBudget)
	if status, got = d.ask(d.request(d.ids[0])); status != http.StatusOK || got[0].State != bridge.ListWavePicture {
		t.Fatalf("after it: status %d, %s", status, states(got))
	}
	// A deck heard before that is loading is busy, not silent: the hook must not count it against it.
	done = d.a.noteRBLoad()
	defer done()
	if status, got = d.ask(d.request(d.ids[1])); status != http.StatusOK || got[0].State != bridge.ListWaveLater {
		t.Fatalf("a load on a deck heard before: status %d, %s", status, states(got))
	}
}

// An older EngineX in the other deck has no such question: it is asked once, then left alone.
func TestLinkedDecksListWithAnOlderDeck(t *testing.T) {
	var questions, loads atomic.Int32
	d := listLinkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case RekordboxPeerOnDemandRoute:
				loads.Add(1)
				next.ServeHTTP(w, r)
			case RekordboxPeerListWavesRoute:
				questions.Add(1)
				http.NotFound(w, r)
			case "/peer/decks":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"decks":[{"link":%q}]}`, linkFileOwner)
			default:
				next.ServeHTTP(w, r)
			}
		})
	})
	for i := range 3 {
		if status, got := d.ask(d.request(d.ids[i%2])); status != http.StatusNotFound {
			t.Fatalf("status %d, %s", status, states(got))
		}
	}
	if n := questions.Load(); n != 1 {
		t.Fatalf("an older deck was asked %d times", n)
	}
	if n := loads.Load(); n != 0 {
		t.Fatalf("browsing asked the LOAD's route %d times", n)
	}
}

// A deck that stops answering (its cable pulled) is reported so, at once from the second row on: the hook counts it and
// leaves the deck alone. "Later", which it does not count, is only for a deck not heard from yet.
func TestLinkedDecksListWhenTheDeckStopsAnswering(t *testing.T) {
	var cut atomic.Bool
	release := make(chan struct{})
	d := listLinkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cut.Load() {
				<-release
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	defer close(release)
	if status, got := d.ask(d.request(d.ids[0])); status != http.StatusOK {
		t.Fatalf("status %d, %s", status, states(got))
	}
	cut.Store(true)
	if status, got := d.ask(d.request(d.ids[1])); status != http.StatusServiceUnavailable {
		t.Fatalf("status %d, %s", status, states(got))
	}
	// What is kept is still given.
	if status, got := d.ask(d.request(d.ids[0])); status != http.StatusOK || got[0].State != bridge.ListWavePicture {
		t.Fatalf("status %d, %s", status, states(got))
	}
	time.Sleep(d.b.rbLinkBudget()) // the question under way gives up
	t0 := time.Now()
	if status, got := d.ask(d.request(d.ids[1])); status != http.StatusServiceUnavailable || time.Since(t0) > 100*time.Millisecond {
		t.Fatalf("status %d, %s after %v", status, states(got), time.Since(t0))
	}
}

// A deck that accepts the question and does not answer holds the hook no longer than it waits.
func TestLinkedDecksListWithASilentDeck(t *testing.T) {
	release := make(chan struct{})
	d := listLinkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == RekordboxPeerListWavesRoute {
				<-release
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	defer close(release)
	t0 := time.Now()
	status, got := d.ask(d.request(d.ids[0]))
	if took := time.Since(t0); status != http.StatusTooManyRequests || took > 700*time.Millisecond {
		t.Fatalf("status %d, %s after %v", status, states(got), took)
	}
}

// The unit's own Engine Link id comes with the screen's settings poll, on every model and in every layout, and from
// nowhere on the network. Without it a console with no linked view on answered a linked deck about nothing on its drives.
func TestOwnLinkIDComesWithTheScreensPoll(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	poll := func(from string) {
		r := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
		r.RemoteAddr = from
		r.Header.Set("X-EngineX-Link", "{"+strings.ToUpper(linkFileOwner)+"}")
		s.uiStatus(httptest.NewRecorder(), r)
	}
	poll("192.168.1.20:40000")
	if id := s.ownLinkUUID(); id != "" {
		t.Fatalf("believed from the network: %q", id)
	}
	poll("127.0.0.1:40000")
	if id := s.ownLinkUUID(); id != linkFileOwner {
		t.Fatalf("own id %q, want %q", id, linkFileOwner)
	}
}

// A delayed answer from before a reopen must not feed the new library epoch, even for the same UUID and row.
func TestLinkedDecksListIgnoresPreviousOpen(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var asks atomic.Int32
	d := listLinkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != RekordboxPeerListWavesRoute {
				next.ServeHTTP(w, r)
				return
			}
			var req rbListRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.IDs) != 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			n := asks.Add(1)
			if n == 1 {
				close(entered)
				<-release
			}
			w.Header().Set("X-RB-Owner", linkFileOwner)
			writeListWaves(w, []bridge.ListWave{{ID: req.IDs[0], State: bridge.ListWavePicture, Raw: bytes.Repeat([]byte{byte(n)}, bridge.ListWaveLen)}})
		})
	})
	old := d.request(d.ids[0])
	oldDone := make(chan struct{})
	go func() { defer close(oldDone); d.ask(old) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("old list question did not reach the owner")
	}
	// Capture the flight before releasing it so the assertion after its completion checks publication, not only HTTP arrival.
	d.b.rbList.mu.Lock()
	var flight *rbListFlight
	for _, f := range d.b.rbList.flights {
		flight = f
	}
	d.b.rbList.mu.Unlock()
	fresh := old
	fresh.Epoch = "1-2"
	code, got := d.ask(fresh)
	close(release)
	<-oldDone
	if flight == nil {
		t.Fatal("old list question had no flight")
	}
	select {
	case <-flight.done:
	case <-time.After(3 * time.Second):
		t.Fatal("old list flight did not complete")
	}
	if code != http.StatusOK || len(got) != 1 || !bytes.Equal(got[0].Raw, bytes.Repeat([]byte{2}, bridge.ListWaveLen)) {
		t.Errorf("reopened list while old answer waited: status %d, %s, %d peer requests; want new picture", code, states(got), asks.Load())
	}
	if code, got := d.ask(fresh); code != http.StatusOK || len(got) != 1 || !bytes.Equal(got[0].Raw, bytes.Repeat([]byte{2}, bridge.ListWaveLen)) {
		t.Errorf("reopened list after old answer arrived: status %d, %s, %d peer requests; want new picture", code, states(got), asks.Load())
	}
}

func TestLinkedDeckListForgetsAddressOfDifferentOwner(t *testing.T) {
	var asks atomic.Int32
	d := listLinkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != RekordboxPeerListWavesRoute || asks.Add(1) == 1 {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("X-RB-Owner", "7f3c2a10-0000-4000-8000-000000000999")
			w.Header().Set("X-RB-Status", "bad_request")
			w.WriteHeader(http.StatusBadRequest)
		})
	})
	if code, _ := d.ask(d.request(d.ids[0])); code != http.StatusOK {
		t.Fatalf("the owner did not answer: %d", code)
	}
	if _, ok := d.b.getCachedLinkPeer(linkFileOwner, time.Now()); !ok {
		t.Fatal("the owner's endpoint was not cached")
	}
	if _, err := d.b.askListWaves(t.Context(), linkFileOwner, rbListRequest{Owner: linkFileOwner, UUID: d.uuid, IDs: d.ids[1:2]}); err != errListLater {
		t.Fatalf("new owner: %v, want retry", err)
	}
	if _, ok := d.b.getCachedLinkPeer(linkFileOwner, time.Now()); ok {
		t.Fatal("kept the cached endpoint after a different owner answered")
	}
}
