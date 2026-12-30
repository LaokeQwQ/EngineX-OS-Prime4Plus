package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const linkFileOwner = "aaaa0001-1111-2222-3333-444455556666"

// linkedDecks is deck A with a rekordbox stick and deck B that loads from it over Engine Link. through stands between them.
func linkedDecks(t *testing.T, through func(http.Handler) http.Handler) (a, b *Server, stick string, ask func(route string, req rbFileRequest) (int, []byte)) {
	t.Helper()
	t.Setenv(rbstate.StageEnv, t.TempDir())
	media := t.TempDir()
	stick = filepath.Join(media, "STICK")
	if err := os.MkdirAll(stick, 0o755); err != nil {
		t.Fatal(err)
	}
	testfixture.LargeExport(t, stick, 2)
	convert(t)(stick)
	a = New(Config{StateDir: t.TempDir(), MediaRoot: media, LinkUUID: linkFileOwner}, nil)
	t.Cleanup(func() { a.Close() })
	var h http.Handler = a
	if through != nil {
		h = through(a)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)

	sock := shortSockPath(t, "rb-ondemand.sock")
	b = New(Config{StateDir: t.TempDir(), MediaRoot: t.TempDir(), RekordboxOnDemandSock: sock, LinkUUID: "bbbb0002-1111-2222-3333-444455556666"}, nil)
	t.Cleanup(func() { b.Close() })
	b.shadow.mu.Lock()
	b.shadow.peerPort, _ = strconv.Atoi(u.Port())
	b.shadow.peers[u.Hostname()] = time.Now()
	b.shadow.mu.Unlock()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	return a, b, stick, func(route string, req rbFileRequest) (int, []byte) {
		t.Helper()
		body, _ := json.Marshal(req)
		resp, err := client.Post("http://unix"+route, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, out
	}
}

func netTrack(i int) string {
	return "net://" + strings.ToUpper(linkFileOwner) + "/STICK/" + testfixture.LargeTrackPath(i)
}

// Deck B gets rekordbox's analysis with its RGB overview, and its large waveform, of a track on deck A's stick: what A's own
// hook gets for the file.
func TestLinkedDeckGetsRekordboxsWaveforms(t *testing.T) {
	a, _, stick, ask := linkedDecks(t, nil)
	local := rbFileRequest{File: filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))}
	for route, what := range map[string]string{RekordboxAnalysisRoute: rbFileAnalysis, RekordboxWaveRoute: rbFileWave} {
		w := httptest.NewRecorder()
		a.answerRekordboxFile(w, t.Context(), what, local)
		status, body := ask(route, rbFileRequest{File: netTrack(1), RGB: what == rbFileAnalysis})
		if status != http.StatusOK || w.Code != http.StatusOK || !bytes.Equal(body, w.Body.Bytes()) {
			t.Fatalf("%s: status %d, %d bytes; on deck A %d, %d bytes", what, status, len(body), w.Code, w.Body.Len())
		}
	}
	if _, rgb := parts(t, func() []byte {
		_, x := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(1), RGB: true})
		return x
	}()); len(rgb) == 0 {
		t.Fatal("no RGB overview: Engine would read the track over the network for it")
	}
}

// A real unit names its drives on the network with the socket behind the label, the folder of the mount has the label alone. Until
// 5.4.0.5 r10 the deck with the stick looked for a folder "STICK (USB 2)": no linked deck ever got rekordbox's waveform or
// analysis by the file, and Engine there read or analysed the song again (the maintainer's two SC5000, 2026-12-27).
func TestLinkedDeckNamesTheSocketBehindTheDrive(t *testing.T) {
	a, b, stick, ask := linkedDecks(t, nil)
	named := func(volume string) string { return strings.Replace(netTrack(1), "/STICK/", "/"+volume+"/", 1) }
	for route, what := range map[string]string{RekordboxAnalysisRoute: rbFileAnalysis, RekordboxWaveRoute: rbFileWave} {
		_, want := ask(route, rbFileRequest{File: netTrack(1), RGB: what == rbFileAnalysis})
		for _, volume := range []string{"STICK (USB 2)", "STICK (SD)"} {
			if status, body := ask(route, rbFileRequest{File: named(volume), RGB: what == rbFileAnalysis}); status != http.StatusOK || !bytes.Equal(body, want) {
				t.Errorf("%s of a song on %q: status %d, %d bytes, want %d", what, volume, status, len(body), len(want))
			}
		}
	}
	// The same on the deck that has the stick, and for the copy of a shadow deck on either side.
	want := b.fetchShadowWave(t.Context(), netTrack(1))
	if len(want) == 0 || !bytes.Equal(a.fetchShadowWave(t.Context(), named("STICK (USB 2)")), want) || !bytes.Equal(b.fetchShadowWave(t.Context(), named("STICK (USB 2)")), want) {
		t.Error("the copy of a shadow deck has no waveform for a drive named with its socket")
	}
	for _, other := range []string{"OTHER (USB 2)", "STIC (USB 2)", " (USB 2)", "(USB 2)"} { // another drive is never answered for
		if status, _ := ask(RekordboxWaveRoute, rbFileRequest{File: named(other)}); status != http.StatusNotFound {
			t.Errorf("%q: status %d", other, status)
		}
	}

	if status, _ := ask(RekordboxWaveRoute, rbFileRequest{File: "net://" + linkFileOwner + "/STICK (USB 2)/../../etc/passwd"}); status != http.StatusNotFound {
		t.Errorf("out of the drive: status %d", status)
	}

	// Two drives of one label: the one that has the song. A label that ends like a socket itself is its own folder.
	media := filepath.Dir(stick)
	song := func(folder, inside string) string {
		file := filepath.Join(media, folder, filepath.FromSlash(inside))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	song("TWIN", "Contents/twin/first.mp3")
	if want, got := song("TWIN_1", "Contents/twin/second.mp3"), a.volumeFile("TWIN (USB 2)", "Contents/twin/second.mp3"); got != want {
		t.Errorf("two drives of one label: %s, want %s", got, want)
	}
	// The folder of a drive does not say in which socket it is. Two copies of one stick hold the same song under a name, so either will do;
	// a file of another size is another song, and then nobody here can tell which one is meant.
	p := song("TWIN", "Contents/twin/collision.mp3")
	song("TWIN_1", "Contents/twin/collision.mp3")
	if got := a.volumeFile("TWIN (USB 2)", "Contents/twin/collision.mp3"); got == "" {
		t.Error("two copies of one stick: no file for a song that both hold")
	}
	if err := os.WriteFile(p, []byte("another song by the same name"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.volumeFile("TWIN (USB 2)", "Contents/twin/collision.mp3"); got != "" {
		t.Errorf("two different songs at the same path: chose %s instead of declining", filepath.Dir(got))
	}
	if want, got := song("STICK (USB 2)", "Contents/own/a.mp3"), a.volumeFile("STICK (USB 2)", "Contents/own/a.mp3"); got != want {
		t.Errorf("a label that ends like a socket: %s, want %s", got, want)
	}
}

// The full analysis goes to a deck that then stores the track without rekordbox's cues, in the library on deck A's stick:
// deck A marks the row, as for a load of its own.
func TestLinkedDecksAnalysisMarksTheRow(t *testing.T) {
	_, _, stick, ask := linkedDecks(t, nil)
	s, err := rbstate.Load(filepath.Join(stick, "Engine Library", "Database2"))
	if err != nil {
		t.Fatal(err)
	}
	root, _ := rbstate.StageRoot()
	owed := func() int {
		files, _ := os.ReadDir(filepath.Join(root, s.LibraryUUID, "owed"))
		return len(files)
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(1), RGB: true}); status != http.StatusOK || owed() != 0 {
		t.Fatalf("only the colours: status %d, %d rows marked", status, owed())
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(1)}); status != http.StatusOK || owed() != 1 {
		t.Fatalf("the analysis: status %d, %d rows marked, want 1", status, owed())
	}
}

// Whatever deck A cannot answer leaves the work to Engine, at once: below 500 the hook does not ask again.
func TestLinkedDeckWithoutAnAnswer(t *testing.T) {
	var asked atomic.Int32
	older := func(next http.Handler) http.Handler { // a build without the route
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == RekordboxPeerFileRoute {
				asked.Add(1)
				http.NotFound(w, r)
				return
			}
			if r.URL.Path == "/peer/decks" {
				_ = json.NewEncoder(w).Encode(map[string]any{"decks": []any{map[string]any{"link": linkFileOwner}}})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	_, b, _, ask := linkedDecks(t, older)
	if status, _ := ask(RekordboxWaveRoute, rbFileRequest{File: netTrack(1)}); status != http.StatusNotFound || asked.Load() == 0 {
		t.Fatalf("an older deck: status %d after %d questions", status, asked.Load())
	}
	before := asked.Load()
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(2)}); status != http.StatusNotFound || asked.Load() != before {
		t.Fatalf("an older deck is asked at every load: status %d, %d more questions", status, asked.Load()-before)
	}
	if b.isLinkPeerNegCached(linkFileOwner, time.Now()) {
		t.Fatal("the row fill is switched off for that deck too")
	}
	for name, file := range map[string]string{
		"another deck, not there":     "net://cccc0003-1111-2222-3333-444455556666/STICK/" + testfixture.LargeTrackPath(1),
		"the deck's internal library": "net://" + linkFileOwner + "/(Unknown)/Music/a.mp3",
		"no file":                     "net://" + linkFileOwner + "/STICK",
		"out of the volume":           "net://" + linkFileOwner + "/../etc/passwd",
	} {
		if status, _ := ask(RekordboxWaveRoute, rbFileRequest{File: file}); status != http.StatusNotFound {
			t.Errorf("%s: status %d", name, status)
		}
	}
}

func TestLinkedDeckAnswersOnlyForItsRekordboxDrives(t *testing.T) {
	_, _, stick, ask := linkedDecks(t, nil)
	if err := os.WriteFile(filepath.Join(stick, "secret.txt"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{
		"a file that is no track":       "net://" + linkFileOwner + "/STICK/secret.txt",
		"a volume that is not there":    "net://" + linkFileOwner + "/OTHER/" + testfixture.LargeTrackPath(1),
		"a path that leaves the volume": "net://" + linkFileOwner + "/STICK/../../etc/passwd",
	} {
		if status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status == http.StatusOK || status >= 500 {
			t.Errorf("%s: status %d, %.40q", name, status, body)
		}
	}
	// The DJ switched the import off for the stick.
	if err := os.WriteFile(filepath.Join(stick, "ENGINEX-RB-OFF"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _ := ask(RekordboxWaveRoute, rbFileRequest{File: netTrack(1)}); status != http.StatusNotFound {
		t.Errorf("a stick with the import off: status %d", status)
	}
}

// A deck whose stream-sync hangs does not hold the hook up longer than the hook waits itself.
// A deck that hangs costs a load no more than a row's question does, one that goes away in the middle ends the question,
// and only a deck that says so itself is worth asking again.
func TestLinkedDeckThatHangs(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	const none, middle, slow = 0, 1, 2
	var how atomic.Int32
	_, b, _, ask := linkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case how.Load() == none:
				select {
				case <-hang:
				case <-r.Context().Done():
				}
			case r.Method == http.MethodGet:
				next.ServeHTTP(w, r)
			case how.Load() == middle:
				panic(http.ErrAbortHandler)
			default:
				w.Header().Set("X-RB-Owner", linkFileOwner)
				writeOnDemandError(w, context.DeadlineExceeded)
			}
		})
	})
	b.rbLinkMu.Lock()
	b.rbLinkAnswerBudget = 200 * time.Millisecond
	b.rbLinkMu.Unlock()
	b.setCachedLinkPeer(linkFileOwner, "127.0.0.1", time.Now()) // it was there a moment ago
	for _, route := range []string{RekordboxAnalysisRoute, RekordboxWaveRoute} {
		how.Store(none)
		start := time.Now()
		if status, _ := ask(route, rbFileRequest{File: netTrack(1)}); status != http.StatusNotFound || time.Since(start) > time.Second {
			t.Errorf("%s, no answer: status %d after %v", route, status, time.Since(start))
		}
		how.Store(middle)
		if status, _ := ask(route, rbFileRequest{File: netTrack(1)}); status != http.StatusNotFound {
			t.Errorf("%s, gone in the middle: status %d", route, status)
		}
		how.Store(slow)
		if status, _ := ask(route, rbFileRequest{File: netTrack(1)}); status != http.StatusGatewayTimeout {
			t.Errorf("%s, a slow stick: status %d", route, status)
		}
	}
}

// A picture that takes long must not cost another load its cues: the questions for the rows have slots of their own.
func TestSlowPicturesLeaveALinkedLoadItsCues(t *testing.T) {
	_, b, stick, _ := linkedDecks(t, nil)
	db, err := sql.Open("sqlite", filepath.Join(stick, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	row := rbPeerOnDemandRequest{Owner: linkFileOwner, VolHint: "STICK"}
	if err := db.QueryRow(`SELECT id, path, pdbImportKey, (SELECT uuid FROM Information) FROM Track LIMIT 1`).Scan(&row.ID, &row.Path, &row.ImportKey, &row.UUID); err != nil {
		t.Fatal(err)
	}
	b.shadow.mu.Lock()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(b.shadow.peerPort))
	b.shadow.mu.Unlock()
	for range rbLinkMaxConcurrentLAN { // each holds its slot until its time is up
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := io.WriteString(c, "POST "+RekordboxPeerFileRoute+" HTTP/1.1\r\nHost: deck\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	body, _ := json.Marshal(row)
	resp, err := http.Post("http://"+addr+RekordboxPeerOnDemandRoute, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the row of a load, with its cues: status %d (%s)", resp.StatusCode, resp.Header.Get("X-RB-Status"))
	}
}

// Deck A is there and still reads its stick when the time for one question is over: the hook asks again and gets
// rekordbox's analysis, where "not there" had Engine read the whole track over the network and store its own grid.
func TestSlowStickInALinkedDeckIsAskedAgain(t *testing.T) {
	var asked atomic.Int32
	_, _, _, ask := linkedDecks(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == RekordboxPeerFileRoute && r.Method == http.MethodPost && asked.Add(1) == 1 {
				_, _ = io.Copy(io.Discard, r.Body)
				<-r.Context().Done()
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(1)}); status != http.StatusGatewayTimeout {
		t.Fatalf("a slow stick: status %d, below 500 the hook does not ask again", status)
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: netTrack(1)}); status != http.StatusOK {
		t.Fatalf("asked again: status %d", status)
	}
}
