package webui

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A linked player loads a song rekordbox has no beat grid for from the other player's stick (#606 No. 23): the player
// with the stick gives the cues and loops, and the note of them lies on that stick, under its library's id.
func TestLinkedDeckGetsTheCuesOfASongWithoutAGrid(t *testing.T) {
	_, b, stick, _ := linkedDecks(t, nil)
	makeGridlessCueFixture(t, stick)
	dir := filepath.Join(stick, "Engine Library", "Database2")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := snap.Tracks[rbstate.FoldPath(testfixture.LargeTrackPath(1))]
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var key int64
	err = db.QueryRow(`SELECT pdbImportKey FROM Track WHERE id=?`, tr.EngineID).Scan(&key)
	if db.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(rbOnDemandRequest{DB: "net://" + linkFileOwner + "/STICK/Engine Library/Database2/m.db",
		UUID: snap.LibraryUUID, Path: "../" + tr.Rel, ID: tr.EngineID, ImportKey: key})
	if err != nil {
		t.Fatal(err)
	}

	answer := httptest.NewRecorder()
	b.serveRekordboxOnDemand(answer, httptest.NewRequest(http.MethodPost, RekordboxOnDemandRoute, bytes.NewReader(body)), true)
	if answer.Code != http.StatusOK {
		t.Fatalf("the linked player got %d: %s", answer.Code, answer.Body)
	}
	p, err := rbstate.DecodePerf(answer.Body.Bytes())
	if err != nil || len(p.QuickCues) == 0 || len(p.Beats) != 0 || len(p.TrackData) != 0 || p.Complete {
		t.Fatalf("not cues and loops alone: %v", err)
	}
	note, err := os.ReadFile(filepath.Join(dir, ".rb-cues-filled"))
	if err != nil || !bytes.Contains(note, []byte(`"u":"`+snap.LibraryUUID+`","id":`+strconv.FormatInt(tr.EngineID, 10)+`,`)) {
		t.Fatalf("no note on the drive that has the song: %v %s", err, note)
	}
}

func makeGridlessCueFixture(t *testing.T, stick string) {
	t.Helper()
	for _, ext := range []string{"DAT", "EXT"} {
		file := filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000."+ext)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		head := int(binary.BigEndian.Uint32(raw[4:]))
		bare := bytes.Clone(raw[:head])
		for off := head; off < len(raw); {
			n := int(binary.BigEndian.Uint32(raw[off+8:]))
			if tag := string(raw[off : off+4]); tag != "PQTZ" && tag != "PQT2" {
				bare = append(bare, raw[off:off+n]...)
			}
			off += n
		}
		binary.BigEndian.PutUint32(bare[8:], uint32(len(bare)))
		out, _, err := rekordbox.RewriteANLZCues(bare, []rekordbox.Cue{{HotCue: 1, TimeMS: 500}, {TimeMS: 700}}, ext == "EXT", false)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOnDemandDoesNotUseGridlessCuesAfterTheirFilesChange(t *testing.T) {
	a, _, stick, _ := linkedDecks(t, nil)
	makeGridlessCueFixture(t, stick)
	dir := filepath.Join(stick, "Engine Library", "Database2")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := snap.Tracks[rbstate.FoldPath(testfixture.LargeTrackPath(1))]
	if tr == nil {
		t.Fatal("missing fixture song")
	}
	req := bridge.OnDemandRequest{Mount: stick, UUID: snap.LibraryUUID, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1}
	b := a.rbOnDemandBuilder()
	id, canonical, _, err := a.resolveOnDemandIdentityWithImportKey(t.Context(), b, req, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Build(t.Context(), canonical)
	var cues *bridge.CuesOnly
	if !errors.As(err, &cues) {
		t.Fatalf("no original cues-only result: %v", err)
	}
	f := &rbOnDemandFlight{done: make(chan struct{}), cancel: func() {}, err: cues}
	a.rbOnDemandCacheMu.Lock()
	a.rbOnDemandFlights = map[onDemandVerifiedID]*rbOnDemandFlight{id: f}
	a.rbOnDemandCacheMu.Unlock()
	var closed bool
	defer func() {
		if !closed {
			close(f.done)
		}
	}()
	got := make(chan error, 1)
	go func() { _, err := a.buildOnDemandEntry(t.Context(), req, false); got <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.rbOnDemandCacheMu.Lock()
		joined := f.waiters > 0
		a.rbOnDemandCacheMu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the waiter did not join the flight")
		}
		time.Sleep(time.Millisecond)
	}
	file := filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000.EXT")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	newCues := []rekordbox.Cue{{HotCue: 2, TimeMS: 1400}, {HotCue: 3, TimeMS: 1900}}
	body, _, err := rekordbox.RewriteANLZCues(raw, newCues, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	close(f.done)
	closed = true
	select {
	case err := <-got:
		if !errors.Is(err, bridge.ErrOnDemandUnavailable) || errors.As(err, &cues) {
			t.Fatalf("served stale gridless result after its cue file changed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the waiter did not finish")
	}
}
