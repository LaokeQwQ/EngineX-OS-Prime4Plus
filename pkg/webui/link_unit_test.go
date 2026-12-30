package webui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// #579: a unit in the Stock layout, and every all-in-one, told a CDJ nothing about its decks. Now the light deck clock is asked for
// while a CDJ is on the link, and the CDJ gets the song, the tempo, MASTER and the place in the song from it.
func TestACDJHearsAUnitInTheStockLayout(t *testing.T) {
	root := t.TempDir()
	testfixture.Export(t, root)
	media := t.TempDir()
	if err := os.Rename(root, filepath.Join(media, "STICK")); err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(media, "STICK")
	cdj, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, 4, 2), Port: 50002})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	defer cdj.Close()
	at := "127.63.4.1:0"
	s := New(Config{StateDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{Root: root, IP: net.IPv4(127, 63, 4, 1), MAC: net.HardwareAddr{2, 0, 0, 0, 4, 1}, Name: "EngineX SC6000",
		DBAddr: at, PortmapAddr: at, DiscoveryAddr: at, StatusAddr: at, BeatAddr: at, AnnounceAddr: "127.63.4.1:9", ProbeDuration: 20 * time.Millisecond}}, nil)
	defer endsWithin(t, 30*time.Second, "the service", s.Close)
	s.shadow.mediaRoot = media
	s.prolinkShareOn.Store(true)
	if err := s.prolinkExport.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if s.deckClockWanted(time.Now()) {
		t.Fatal("nobody is on the link, and the decks are asked all the same")
	}
	st := s.prolinkExport.Status()
	to, _ := net.ResolveUDPAddr("udp4", st.DiscoveryAddress)
	hello := make([]byte, 0x36)
	copy(hello, "Qspt1WmJOL\x06\x00CDJ-3000")
	hello[0x20], hello[0x21], hello[0x23], hello[0x24], hello[0x25], hello[0x34], hello[0x35] = 1, 3, 0x36, 1, 1, 1, 0x64
	copy(hello[0x26:], []byte{2, 0, 0, 0, 4, 2, 127, 63, 4, 2})
	for range 3 {
		_, _ = cdj.WriteToUDP(hello, to)
		time.Sleep(20 * time.Millisecond)
	}
	if !s.deckClockWanted(time.Now()) {
		t.Fatal("a CDJ is on the link, and the decks are not asked what they do")
	}
	for st.Number == 0 && !t.Failed() {
		time.Sleep(5 * time.Millisecond)
		st = s.prolinkExport.Status()
	}
	song := testLibraryOf(t, root).Tracks[0]
	testfixture.Write(t, root, song.Path[1:], testfixture.WAV(true)) // under the name the library has
	post := func(decks ...map[string]any) {
		t.Helper()
		for _, d := range decks {
			d["at"] = time.Now().UnixMilli()
		}
		b, _ := json.Marshal(decks)
		w := httptest.NewRecorder()
		s.deckClockPost(w, httptest.NewRequest("POST", "/v1/enginex/clock", bytes.NewReader(b)))
		if w.Code != 200 && w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
	}
	first := func(playing, master bool, press int) map[string]any {
		return map[string]any{"deck": 1, "playing": playing, "master": master, "bpm": 120.0, "currentBpm": 123.0, "beat": 1.0, "positionMs": 1200.0, "masterPress": press,
			"net": "net://0000/STICK" + song.Path, "streamUri": ""}
	}
	second := map[string]any{"deck": 2, "playing": false, "master": false, "bpm": 0.0, "currentBpm": 0.0, "beat": 0.0, "positionMs": 0.0, "net": ""}
	// what the CDJ hears: our status, until it says what is looked for
	hears := func(what string, is func([]byte) bool) {
		t.Helper()
		b, last := make([]byte, 2048), []byte(nil)
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			post(first(true, true, 0), second)
			_ = cdj.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, _, err := cdj.ReadFromUDP(b)
			if err == nil && n >= 0x11c && b[10] == 0x0a {
				if last = bytes.Clone(b[:n]); is(last) {
					return
				}
			}
		}
		t.Fatalf("the CDJ does not hear %s: % x", what, last[:min(len(last), 0xa8)])
	}
	hears("that a deck plays, is MASTER and has 120 BPM at +2.5 %", func(b []byte) bool {
		return b[0x89]&0x60 == 0x60 && binary.BigEndian.Uint16(b[0x92:]) == 12000 && binary.BigEndian.Uint32(b[0x8c:]) == 1074790 && b[0x21] == st.Number
	})
	hears("which song it is", func(b []byte) bool {
		return b[0x28] == st.Number && b[0x29] == 3 && b[0x2a] == 1 && binary.BigEndian.Uint32(b[0x2c:]) == song.ID
	})
	hears("who we are", func(b []byte) bool { return strings.HasPrefix(string(b[11:]), "EngineX SC6000\x00") })
	if n := s.prolinkExport.Status().Number; n != st.Number {
		t.Fatalf("our number went from %d to %d when the decks were known", st.Number, n)
	}
}

// Which deck the unit speaks for, and that MASTER goes by the DJ's press.
func TestTheUnitSpeaksForTheDeckThatLeads(t *testing.T) {
	yes := true
	deck := func(n int, playing bool, master *bool, net string) deckState {
		return deckState{Deck: n, Playing: playing, Master: master, Net: net}
	}
	for _, c := range []struct {
		d    deckState
		rank int
	}{{deck(1, true, &yes, "net://a/b/c"), 4}, {deck(1, true, nil, "net://a/b/c"), 3}, {deck(1, false, &yes, "net://a/b/c"), 2}, {deck(1, false, nil, "net://a/b/c"), 1}, {deck(1, false, &yes, ""), 0}} {
		if got := linkRank(c.d); got != c.rank {
			t.Errorf("%+v: rank %d, want %d", c.d, got, c.rank)
		}
	}
	for board, name := range linkNames {
		if n := linkName(board); len(n) > 19 || !strings.HasPrefix(n, "EngineX ") || name == "" {
			t.Errorf("%s is %q on the link", board, n)
		}
	}
	for _, board := range []string{"SC5000", "SC5000M", "SC6000", "SC6000M", "PRIME4", "PRIME2", "PRIMEGO", "MIXSTREAMPRO", "SCLIVE4", "SCLIVE2", "PRIME4PLUS", "PRIMEGOPLUS", "MIXSTREAMPROPLUS",
		"MIXSTREAMPROGO", "PRIME4G2", "SYSTEMONE"} {
		if linkName(board) == "" {
			t.Error("no name for", board)
		}
	}
}

func testLibraryOf(t *testing.T, root string) *rekordbox.Library {
	t.Helper()
	lib, err := rekordbox.ReadPDB(filepath.Join(root, "PIONEER", "rekordbox", "export.pdb"))
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// What the screen reads of a playing deck is now and then as old as its last picture. The reports here are those of the real Engine
// under load: the line stays within a few ms all the same, and goes with the deck when that is moved.
func TestTheUnitsPlaceInTheSongIsNotTheScreensLastPicture(t *testing.T) {
	const start = int64(1_700_000_000_000)
	late := []float64{4, 3, 3, 88, 3, 6, 2, 101, 110, 4, 1, 4, 0, 117, 2, 7, 2, 1, 95, 94, 96, 3, 5, 0, 200, 4, 2, 180, 1, 3}
	var l linkLine
	before := 0.0
	for i, d := range late {
		now := start + int64(i)*100
		real := 5000 + float64(i)*100*1.08
		said := max(real-d*1.08, before) // an old picture, never one from before the last report's
		before = said
		if got := said + l.put("a", true, 1.08, now, said, 0); i > 2 && math.Abs(got-real) > 7 {
			t.Fatalf("report %d is %.0f ms old, and the deck is taken to be %.1f ms from where it is", i, d, got-real)
		}
	}
	at := start + int64(len(late))*100
	for _, c := range []struct {
		what string
		ms   float64
	}{{"a jump ahead", 90000}, {"a loop goes back", 88125}, {"a hot cue", 1000}} {
		for i := range 4 {
			if got := c.ms + float64(i)*100 + l.put("a", true, 1, at, c.ms+float64(i)*100, 0); math.Abs(got-c.ms-float64(i)*100) > 7 {
				t.Fatalf("%s: the deck is taken to be at %.0f, it is at %.0f", c.what, got, c.ms+float64(i)*100)
			}
			at += 100
		}
	}
	// A hand on the platter: the deck falls behind for good, a little with each report.
	ms := 1400.0
	for range 12 {
		ms += 90
		l.put("a", true, 1, at, ms, 0)
		at += 100
	}
	if off := l.line - ms; off > 55 {
		t.Fatalf("a slowed deck is taken to be %.0f ms ahead of where it is", off)
	}
	if late := l.put("a", false, 1, at, 500, 0); late != 0 {
		t.Fatal("a deck that stands is where it says:", late)
	}
}

// The place of a deck counts once several reports agree. After a hot cue up to four in a row are from the screen's last picture, each as
// late as the other: a CDJ got the first beats 100 ms late.
func TestTheFirstReportsAfterAJumpAreNotBelieved(t *testing.T) {
	at := int64(1_700_000_000_000)
	for _, c := range []struct {
		what string
		late []float64
		from int // the first report after which the place may count
	}{
		{"four old pictures", []float64{98, 96, 94, 96, 6, 3, 4, 2}, 5},
		{"old and new in turn", []float64{95, 5, 100, 94, 3, 1, 0, 3}, 4},
		{"none", []float64{4, 3, 0, 4, 2, 5, 1, 0}, 4},
	} {
		var l linkLine
		at += 5000
		first := -1
		for i, d := range c.late {
			real := 40000 + float64(i)*100
			late := l.put("a", true, 1, at+int64(i)*100, real-d, 0)
			if !l.known {
				continue
			}
			if first < 0 {
				first = i
			}
			if off := real - d + late - real; math.Abs(off) > 12 {
				t.Fatalf("%s: after report %d the place counts and is %.0f ms wrong", c.what, i, off)
			}
		}
		if first < c.from || first > c.from+1 {
			t.Fatalf("%s: the place counts from report %d, wanted %d", c.what, first, c.from)
		}
	}
}

// A busy unit tells of its decks two or three times a second instead of ten. These are the reports of the SC6000's own software after a hot
// cue on such a one: two that agree are enough there, and the CDJ does not wait two seconds for the next beat.
func TestABusyUnitDoesNotHoldItsBeatsBackForLong(t *testing.T) {
	var l linkLine
	from := int64(1_700_000_000_000)
	for i, r := range []struct {
		at   int64
		late float64
	}{{734, 3}, {916, 185}, {1265, 0}, {1684, 221}, {2054, 3}} {
		real := 4800 + float64(r.at-734)
		late := l.put("a", true, 1, from+r.at, real-r.late, 60000/128.0)
		if l.known != (i >= 2) {
			t.Fatalf("%d ms after the first report the place counts: %v", r.at-734, l.known)
		}
		if off := late - r.late; l.known && math.Abs(off) > 5 {
			t.Fatalf("report %d: %.0f ms beside the deck", i, off)
		}
	}
}

// A loop goes back by whole beats: the beats go on, and none is held back while it goes round.
func TestTheBeatsGoOnInALoop(t *testing.T) {
	const beat = 60000 / 128.0
	var l linkLine
	at, ms := int64(1_700_000_000_000), 30000.0
	for i := range 80 {
		if ms >= 30000+4*beat {
			ms -= 4 * beat
		}
		l.put("a", true, 1, at, ms-float64(i%3)*2, beat)
		if i >= linkSure && !l.known {
			t.Fatalf("report %d: the loop went round and the place is not believed", i)
		}
		if off := l.line - ms; i >= linkSure && math.Abs(off) > 7 {
			t.Fatalf("report %d: %.0f ms beside the deck", i, off)
		}
		at, ms = at+100, ms+100
	}
	if l.put("a", true, 1, at, ms-1000.5, beat); l.known {
		t.Fatal("a jump to another place in the beat is believed at once")
	}
}

// In the four-deck layout the place counts a moment after a jump, and at once when a loop goes round.
func TestThePlaceOfAFourDeckDeckCountsWhenItHasSettled(t *testing.T) {
	now := time.Now()
	was := deckState{Deck: 1, Playing: true, rawNet: "a", BPM: 120, PositionMS: 60000, At: 1_700_000_000_000, Jumps: 3, knownFrom: now.Add(-time.Minute)}
	for _, c := range []struct {
		what  string
		do    func(d *deckState)
		holds bool
	}{
		{"it plays on", func(*deckState) {}, false},
		{"a loop of four beats goes round", func(d *deckState) { d.Jumps++; d.PositionMS -= 2000 }, false},
		{"a jump", func(d *deckState) { d.Jumps++; d.PositionMS = 30180 }, true},
		{"it stops", func(d *deckState) { d.Playing = false }, true},
		{"another song", func(d *deckState) { d.rawNet = "b" }, true},
	} {
		d := was
		d.At, d.PositionMS = was.At+500, was.PositionMS+500
		c.do(&d)
		if got := placeKnownFrom(was, d, now); got.After(now) != c.holds {
			t.Fatalf("%s: the place counts from %v on", c.what, got.Sub(now))
		}
	}
	if placeKnownFrom(deckState{}, was, now) != now.Add(linkSettled) {
		t.Fatal("the first word of a deck is believed")
	}
}

// The screen stands still in the middle of a song, for a list that scrolls or a cover: no report comes, then one from the picture before it,
// or several. A deck that ran evenly runs on, and its beats with it.
func TestADeckRunsOnWhileTheScreenStandsStill(t *testing.T) {
	for _, still := range []int64{150, 400, 900, 1700} {
		for old := range 4 { // reports from the last picture when it moves again
			var l linkLine
			at := int64(1_700_000_000_000)
			real := func() float64 { return float64(at-1_700_000_000_000)*1.03 + 20000 }
			say := func(ms float64) {
				t.Helper()
				off := ms + l.put("a", true, 1.03, at, ms, 60000/128.0) - real()
				if at > 1_700_000_000_000+600 && (!l.known || math.Abs(off) > 8) {
					t.Fatalf("the screen stood still for %d ms, %d old reports: known %v, %.0f ms beside the deck", still, old, l.known, off)
				}
			}
			for i := range 12 {
				say(real() - float64(i%4)*2)
				at += 100
			}
			before := real()
			at += still
			for i := range old {
				say(before + float64(i))
				at += 20
			}
			for i := range 12 {
				say(real() - float64(i%3)*2)
				at += 100
			}
		}
	}
}

// Half of all reports are old for as long as the screen is busy, and the deck runs on all the same.
func TestADeckRunsOnUnderABusyScreen(t *testing.T) {
	var l linkLine
	at, shown := int64(0), 0.0
	for i := range 200 {
		real := float64(at) + 5000
		if i%7 == 0 || i%7 == 3 || i < 8 { // a new picture
			shown = real - float64(i%5)
		}
		off := shown + l.put("a", true, 1, at+1_700_000_000_000, shown, 60000/128.0) - real
		if i > 8 && (!l.known || math.Abs(off) > 8) {
			t.Fatalf("report %d: known %v, %.0f ms beside the deck", i, l.known, off)
		}
		at += 100
	}
}

// What Engine draws is heard a little later: a CDJ gets our beats when they are heard, in the four-deck layout too (#579). There they came
// early by what the sound card takes.
func TestThePlaceOfADeckIsSentForWhenItIsHeard(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	at := time.Now().UnixMilli()
	w := httptest.NewRecorder()
	s.decksPost(w, httptest.NewRequest("POST", "/v1/enginex/decks", strings.NewReader(fmt.Sprintf(`[{"deck":1,"playing":true,"master":true,"bpm":120,"beat":1.5,"positionMs":750,"at":%d}]`, at))))
	if w.Code != 200 || len(s.shadow.ownDecks) != 1 {
		t.Fatalf("%d %s, %d decks", w.Code, w.Body, len(s.shadow.ownDecks))
	}
	if late := s.shadow.ownDecks[0].At.Sub(time.UnixMilli(at)); late != linkSound || late < 3*time.Millisecond || late > 15*time.Millisecond {
		t.Errorf("a place that Engine draws now is said to be heard after %v", late)
	}
}
