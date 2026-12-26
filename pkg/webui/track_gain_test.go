package webui

import (
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

const tgUUID = "0a1b2c3d-aaaa-bbbb-cccc-0123456789ab"

// overviewBlob builds a raw overviewWaveFormData with every bin at the three bytes given.
func tgOverviewBlob(t *testing.T, low, mid, high byte) []byte {
	raw := make([]byte, 24, 24+3*1024+3)
	binary.BigEndian.PutUint64(raw[0:], 1024)
	binary.BigEndian.PutUint64(raw[8:], 1024)
	binary.BigEndian.PutUint64(raw[16:], math.Float64bits(100))
	for i := 0; i < 1024; i++ {
		raw = append(raw, low, mid, high)
	}
	raw = append(raw, low, mid, high)
	b, err := enginedb.QCompress(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// tgServer starts a server with one Engine library (tracks 1: has an overview, 2: none) under a fake media root.
func tgServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	media := t.TempDir()
	dbDir := filepath.Join(media, "USB1", "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, overviewWaveFormData BLOB)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Track 1: low 120, mid 120, high 40 (a mid-loud signal), track 3: silence.
	db.Exec(`INSERT INTO Information(uuid) VALUES(?)`, tgUUID)
	db.Exec(`INSERT INTO PerformanceData VALUES(1,?)`, tgOverviewBlob(t, 120, 120, 40))
	db.Exec(`INSERT INTO PerformanceData VALUES(3,?)`, tgOverviewBlob(t, 0, 0, 0))
	db.Close()

	oldFeed, oldDir := trackGainFeedPath, analyzer.LoudnessDir
	trackGainFeedPath = filepath.Join(t.TempDir(), "track-gain")
	analyzer.LoudnessDir = t.TempDir()
	trackGainState.Lock()
	trackGainState.f, trackGainState.loud = nil, [4]*analyzer.TrackLoudness{}
	trackGainState.Unlock()
	t.Cleanup(func() { trackGainFeedPath, analyzer.LoudnessDir = oldFeed, oldDir })

	ui := t.TempDir()
	s := New(Config{UIDir: ui, StateDir: t.TempDir()}, nil)
	s.shadow.mediaRoot = media
	s.shadow.dataRoot = t.TempDir()
	srv := httptest.NewServer(s)
	t.Cleanup(func() { srv.Close(); s.Close() }) // its queue still reads the folders above, which change back after this
	return srv, ui, media
}

func tgPost(t *testing.T, base, query string) (int, trackGainReply) {
	t.Helper()
	resp, err := http.Post(base+"/v1/enginex/trackgain?"+query, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r trackGainReply
	json.NewDecoder(resp.Body).Decode(&r)
	return resp.StatusCode, r
}

// tgFeed reads channel ch (0-based) of the feed the way the hook does.
func tgFeed(t *testing.T, ch int) (flags, serial uint32, lufs, peak float32) {
	t.Helper()
	b, err := os.ReadFile(trackGainFeedPath)
	if err != nil || len(b) != 4*trackGainRecordSize {
		t.Fatalf("feed: %v len=%d", err, len(b))
	}
	r := b[ch*trackGainRecordSize:]
	if seq := binary.LittleEndian.Uint32(r); seq == 0 || seq&1 != 0 {
		t.Fatalf("seq %d is not a stable even value", seq)
	}
	if got := binary.LittleEndian.Uint32(r[8:]); got != uint32(ch+1) {
		t.Fatalf("channel field %d", got)
	}
	return binary.LittleEndian.Uint32(r[4:]), binary.LittleEndian.Uint32(r[12:]),
		math.Float32frombits(binary.LittleEndian.Uint32(r[16:])), math.Float32frombits(binary.LittleEndian.Uint32(r[20:]))
}

func TestTrackGainEndpoint(t *testing.T) {
	srv, _, _ := tgServer(t)
	q := "deck=1&databaseUuid=" + tgUUID + "&trackId="

	// Track 1 has only an overview: estimated, no peak. The feed carries the loudness whatever the setting
	// (the hook works out the gain from its own copy of the setting and the board).
	code, r := tgPost(t, srv.URL, q+"1")
	if code != 200 || !r.Known || r.Source != analyzer.LoudnessOverview || r.PeakDB != 0 || r.Line {
		t.Fatalf("overview: code=%d %+v", code, r)
	}
	// The published estimate is the model's plus the bias measured on real tracks (analyzer.OverviewLUFSBias).
	bins := make([][3]uint8, 1024)
	for i := range bins {
		bins[i] = [3]uint8{120, 120, 40}
	}
	if raw, ok := analyzer.EstimateOverviewLUFS(bins); !ok || math.Abs(r.LUFS-(raw+1.4)) > 0.011 {
		t.Fatalf("overview estimate %.3f LUFS, want the model's %.3f plus 1.4 (ok=%v)", r.LUFS, raw, ok)
	}
	flags, serial1, lufs, _ := tgFeed(t, 0)
	if flags != trackGainValid || math.Abs(float64(lufs)-r.LUFS) > 0.011 || lufs > 0 || lufs < -40 {
		t.Fatalf("feed flags=%d lufs=%v reply=%v", flags, lufs, r.LUFS)
	}

	// The BS.1770 sidecar wins over the estimate and carries a peak.
	analyzer.RecordLoudness(tgUUID, 1, &analyzer.Result{LoudnessOK: true, LUFS: -20, SamplePeak: math.Pow(10, -3.0/20)})
	code, r = tgPost(t, srv.URL, q+"1")
	if code != 200 || !r.Known || r.Source != analyzer.LoudnessBS1770 || r.LUFS != -20 || math.Abs(r.PeakDB-(-3)) > 0.011 {
		t.Fatalf("sidecar: code=%d %+v", code, r)
	}
	flags, serial2, lufs, peak := tgFeed(t, 0)
	if flags != trackGainValid|trackGainPeakKnown || lufs != -20 || math.Abs(float64(peak)+3) > 0.011 {
		t.Fatalf("feed flags=%d lufs=%v peak=%v", flags, lufs, peak)
	}
	if serial2 == serial1 {
		t.Error("serial did not move on a new post")
	}

	// Line/Phono sets the flag and keeps the loudness; line=0 without a track clears the flag, the track stays.
	_, r = tgPost(t, srv.URL, "deck=1&line=1")
	if !r.Line || !r.Known {
		t.Fatalf("line=1: %+v", r)
	}
	if flags, _, lufs, _ := tgFeed(t, 0); flags&trackGainLine == 0 || flags&trackGainValid == 0 || lufs != -20 {
		t.Fatalf("line feed: %d %v", flags, lufs)
	}
	_, r = tgPost(t, srv.URL, "deck=1&line=0")
	if r.Line || !r.Known {
		t.Fatalf("line=0: %+v", r)
	}
	if flags, _, _, _ := tgFeed(t, 0); flags != trackGainValid|trackGainPeakKnown {
		t.Fatalf("line off feed: %d", flags)
	}

	// Not analysed: no row, a silent overview, an unknown library, an unreadable blob.
	for _, tc := range []string{"databaseUuid=" + tgUUID + "&trackId=2", "databaseUuid=" + tgUUID + "&trackId=3", "databaseUuid=ffffffff-0000-0000-0000-000000000000&trackId=1"} {
		_, r = tgPost(t, srv.URL, "deck=2&"+tc)
		if r.Known {
			t.Errorf("%s known: %+v", tc, r)
		}
		if flags, _, _, _ := tgFeed(t, 1); flags != 0 {
			t.Errorf("%s: feed flags %d", tc, flags)
		}
	}

	// The two decks are independent, and clear=1 empties one.
	tgPost(t, srv.URL, "deck=2&databaseUuid="+tgUUID+"&trackId=1")
	if flags, _, _, _ := tgFeed(t, 1); flags&trackGainValid == 0 {
		t.Fatal("deck 2 not published")
	}
	tgPost(t, srv.URL, "deck=2&clear=1")
	if flags, _, _, _ := tgFeed(t, 1); flags != 0 {
		t.Fatalf("cleared deck feed flags %d", flags)
	}
	if flags, _, lufs, _ := tgFeed(t, 0); flags&trackGainValid == 0 || lufs != -20 {
		t.Fatalf("deck 1 disturbed: %d %v", flags, lufs)
	}

	// Bad input.
	for _, bad := range []string{"deck=0", "deck=5", "deck=x", "deck=1&trackId=abc&databaseUuid=" + tgUUID, "deck=1&trackId=-1&databaseUuid=" + tgUUID, "deck=1&trackId=1", "deck=1&line=2"} {
		if code, _ := tgPost(t, srv.URL, bad); code != http.StatusBadRequest {
			t.Errorf("%s: code %d", bad, code)
		}
	}
}

// tgPathServer: a drive "SC LIVE 4" whose library lists local files by Track.path relative to "Engine Library"
// (../Music/...), as Engine writes them, and whose rows carry an overview only (no sidecar).
func tgPathServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	srv, _, media := tgServer(t)
	vol := filepath.Join(media, "SC LIVE 4")
	dbDir := filepath.Join(vol, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Music/Artist/Caf\u00e9.mp3", "Music/Other/Caf\u00e9.mp3", "Music/100%_real.flac", "Music/x/z.mp3"} {
		p := filepath.Join(vol, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const uuid = "76f8d2b9-2253-48ec-9cc7-77b1b5a53b4a"
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY, path TEXT, filename TEXT)`,
		`CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, overviewWaveFormData BLOB)`,
		`INSERT INTO Information(uuid) VALUES('` + uuid + `')`,
		// the same file name in two folders; the second row is stored decomposed (NFD)
		`INSERT INTO Track VALUES(7,'../Music/Artist/Caf` + "\u00e9" + `.mp3','Caf` + "\u00e9" + `.mp3')`,
		`INSERT INTO Track VALUES(8,'../Music/Other/Cafe` + "\u0301" + `.mp3','Cafe` + "\u0301" + `.mp3')`,
		`INSERT INTO Track VALUES(9,'../Music/100%_real.flac','100%_real.flac')`,
		`INSERT INTO Track VALUES(10,'../Music/x/z.mp3','z.mp3')`,
		`INSERT INTO Track VALUES(11,'../Music/missing.mp3','missing.mp3')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int{7, 8, 9} {
		db.Exec(`INSERT INTO PerformanceData VALUES(?,?)`, id, tgOverviewBlob(t, 120, 120, 40))
	}
	return srv, uuid, media
}

func TestTrackGainByPath(t *testing.T) {
	srv, uuid, media := tgPathServer(t)
	var logs syncBuffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	esc := url.QueryEscape
	mediaURI := "file://" + (&url.URL{Path: media}).EscapedPath()

	known := func(name, q string) {
		t.Helper()
		code, r := tgPost(t, srv.URL, "deck=1&"+q)
		if code != 200 || !r.Known || r.Source != analyzer.LoudnessOverview {
			t.Errorf("%s: code=%d %+v", name, code, r)
		}
		if flags, _, _, _ := tgFeed(t, 0); flags&trackGainValid == 0 {
			t.Errorf("%s: feed flags %d", name, flags)
		}
	}
	unknown := func(name, q string) {
		t.Helper()
		code, r := tgPost(t, srv.URL, "deck=1&"+q)
		if code != 200 || r.Known {
			t.Errorf("%s: code=%d %+v", name, code, r)
		}
		if flags, _, _, _ := tgFeed(t, 0); flags != 0 {
			t.Errorf("%s: feed flags %d", name, flags)
		}
	}
	// Plain, URL-escaped and decomposed spellings of Engine's network path (host, volume, path).
	known("plain", "net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3")+"&tid=7")
	known("escaped", "net="+esc("net://7a3f/SC%20LIVE%204/Music/Artist/Caf%C3%A9.mp3"))
	known("NFD name", "net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Cafe\u0301.mp3"))
	known("stored NFD row", "net="+esc("net://7a3f/SC LIVE 4/Music/Other/Caf\u00e9.mp3"))
	known("no volume in the path", "net="+esc("net://7a3f/Music/Artist/Caf\u00e9.mp3"))
	known("wildcards in the name", "net="+esc("net://7a3f/SC LIVE 4/Music/100%_real.flac"))
	known("file uri", "uri="+esc(mediaURI+"/SC%20LIVE%204/Music/Artist/Caf%C3%A9.mp3"))
	// The id, when it is there, picks the row; a different one does not break a path that matches.
	known("tid differs", "net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3")+"&tid=99")
	known("tid with a suffix", "net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3")+"&tid=7%3Aabc")

	// No match: a file the library does not list, a row whose file is gone, an unknown file, a name that is not a path.
	unknown("file not in the library", "net="+esc("net://7a3f/SC LIVE 4/Music/x/z.mp3")) // the row has no overview
	unknown("row without a file", "net="+esc("net://7a3f/SC LIVE 4/Music/missing.mp3"))
	unknown("no such file", "net="+esc("net://7a3f/SC LIVE 4/Music/nothing.mp3"))
	unknown("streaming uri", "uri="+esc("streaming://tidal/123"))
	unknown("empty names", "net=&uri=")
	// Path traversal is refused, even onto a file that exists.
	unknown("traversal net", "net="+esc("net://7a3f/SC LIVE 4/Music/../Music/Artist/Caf\u00e9.mp3"))
	unknown("traversal escaped", "net="+esc("net://7a3f/SC%20LIVE%204/%2e%2e/SC%20LIVE%204/Music/Artist/Caf%C3%A9.mp3"))
	unknown("traversal uri", "uri="+esc(mediaURI+"/SC LIVE 4/Music/../Music/Artist/Caf\u00e9.mp3"))
	if code, _ := tgPost(t, srv.URL, "deck=1&net="+strings.Repeat("a", trackGainRawMax+1)); code != http.StatusBadRequest {
		t.Errorf("long name: code %d", code)
	}
	// A sidecar line wins over the overview, found by path too.
	analyzer.RecordLoudness(uuid, 7, &analyzer.Result{LoudnessOK: true, LUFS: -12, SamplePeak: 0.5})
	if _, r := tgPost(t, srv.URL, "deck=1&net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3")); r.Source != analyzer.LoudnessBS1770 || r.LUFS != -12 {
		t.Errorf("sidecar by path: %+v", r)
	}

	// The log line carries the deck, what was resolved, the outcome and the raw names (cut at 200 characters).
	logs.Reset()
	tgPost(t, srv.URL, "deck=2&net="+esc("net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3")+"&uri="+strings.Repeat("u", 300)+"&tid=7")
	line := logs.String()
	for _, want := range []string{"track-gain: deck=2", "src=\"path " + uuid + "/7\"", "known=true", "source=bs1770", "lufs=-12", "net=\"net://7a3f/SC LIVE 4/Music/Artist/Caf\u00e9.mp3\"", strings.Repeat("u", 200) + "...", "tid=\"7\""} {
		if !strings.Contains(line, want) {
			t.Errorf("log line lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, strings.Repeat("u", 201)) {
		t.Errorf("raw name not cut:\n%s", line)
	}
}

// The hook applies a feed record only when it was posted after the Engine process started (the file in /run outlives
// Engine), so every record carries the CLOCK_MONOTONIC time of its post in the last 8 bytes.
func TestTrackGainFeedPostedTime(t *testing.T) {
	srv, _, _ := tgServer(t)
	posted := func(ch int) uint64 {
		b, err := os.ReadFile(trackGainFeedPath)
		if err != nil || len(b) != 4*trackGainRecordSize {
			t.Fatalf("feed: %v len=%d", err, len(b))
		}
		return binary.LittleEndian.Uint64(b[ch*trackGainRecordSize+24:])
	}
	before := trackGainMonoNS()
	if before == 0 {
		t.Skip("no CLOCK_MONOTONIC")
	}
	if code, _ := tgPost(t, srv.URL, "deck=2&clear=1"); code != 200 {
		t.Fatalf("clear: %d", code)
	}
	after := trackGainMonoNS()
	got := posted(1)
	if got < before || got > after {
		t.Fatalf("posted_ns %d outside [%d, %d]: the record is not dated with the post", got, before, after)
	}
	if posted(0) != 0 {
		t.Fatalf("channel 1 was never posted but has a time: %d", posted(0))
	}
	// A later post is dated later; the other channel's record keeps its own time.
	if code, _ := tgPost(t, srv.URL, "deck=1&clear=1"); code != 200 {
		t.Fatal("clear deck 1")
	}
	if posted(0) < got || posted(1) != got {
		t.Fatalf("times: deck1 %d deck2 %d (was %d)", posted(0), posted(1), got)
	}
	// A post that is only the tick's play state does not write the feed: the time stays that of the last real post.
	if code, _ := tgPost(t, srv.URL, "deck=2&play=0"); code != 200 || posted(1) != got {
		t.Fatalf("play-only post changed the feed time: %d -> %d", got, posted(1))
	}
}

// A load must not go through every path of a big library: a reader keeps Engine's writes to that drive waiting. The time is compared with
// what such a read takes on the same library, so a slow host does not matter.
func TestTrackGainByPathDoesNotReadTheWholeLibrary(t *testing.T) {
	srv, _, media := tgPathServer(t)
	db, err := sql.Open("sqlite", filepath.Join(media, "SC LIVE 4", "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{ // the two indexes Engine's schema has, and 150,000 more tracks
		`CREATE UNIQUE INDEX path_ ON Track(path)`, `CREATE INDEX filename_ ON Track(filename)`,
		`INSERT INTO Track WITH RECURSIVE n(i) AS (SELECT 100 UNION ALL SELECT i+1 FROM n WHERE i < 150000) SELECT i, '../Music/A long folder name '||(i%900)||'/'||i||' - A long title of a song (Extended Club Remix).mp3', i||' - A long title of a song (Extended Club Remix).mp3' FROM n`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	best := func(f func()) time.Duration {
		b := time.Hour
		for i := 0; i < 3; i++ {
			at := time.Now()
			f()
			b = min(b, time.Since(at))
		}
		return b
	}
	whole := best(func() {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM Track WHERE path LIKE '%nothing.mp3'`).Scan(&n); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	})
	for _, name := range []string{"SC LIVE 4/Music/Artist/Caf\u00e9.mp3", "SC LIVE 4/Music/Other/Caf\u00e9.mp3"} {
		took := best(func() {
			if code, r := tgPost(t, srv.URL, "deck=1&net="+url.QueryEscape("net://7a3f/"+name)); code != 200 || !r.Known {
				t.Fatalf("%s: %d %+v", name, code, r)
			}
		})
		if took > whole/3 {
			t.Errorf("%s: the load took %v; reading all paths once takes %v", name, took, whole)
		}
	}
}
