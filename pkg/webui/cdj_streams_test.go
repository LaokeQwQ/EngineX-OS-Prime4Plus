package webui

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// clickWAV is a song with a kick on every beat, long enough for a tempo to be found.
func clickWAV(bpm, seconds float64) []byte {
	const rate = 44100
	n := int(seconds * rate)
	pcm := make([]int16, n)
	step := 60 / bpm * rate
	for k := 0; float64(k)*step < float64(n); k++ {
		at := int(math.Round(float64(k) * step))
		for i := 0; i < rate/8 && at+i < n; i++ {
			x := float64(i) / rate
			v := math.Sin(2*math.Pi*(55*x+6*(1-math.Exp(-40*x)))) * math.Exp(-28*x)
			if k%4 != 0 {
				v *= 0.75
			}
			pcm[at+i] = int16(v * 24000)
		}
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	put := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	put(uint32(36 + 2*n))
	b.WriteString("WAVEfmt ")
	put([]uint16{16, 0, 1, 1})
	put([]uint32{rate, 2 * rate})
	put([]uint16{2, 16})
	b.WriteString("data")
	put(uint32(2 * n))
	put(pcm)
	return b.Bytes()
}

// endsWithin runs f, which has to end: a test that waits for ever holds up the whole run, and nobody sees at what.
func endsWithin(t testing.TB, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(limit):
		b := make([]byte, 1<<20)
		t.Errorf("%s does not end within %v:\n%s", what, limit, b[:runtime.Stack(b, true)])
	}
}

type cdjBench struct {
	*testing.T
	s      *Server
	c      *cdjStreams
	stream string
	db     *sql.DB
}

func newCDJBench(t *testing.T, state, stream string) *cdjBench {
	t.Helper()
	old := shadowDataRoot
	shadowDataRoot = t.TempDir()
	t.Cleanup(func() { shadowDataRoot = old })
	if err := os.MkdirAll(offlineEngineDBDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(offlineEngineDBDir(), "stm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{"CREATE TABLE Track(id INTEGER PRIMARY KEY,uri TEXT,path TEXT,title TEXT,artist TEXT,album TEXT,length INTEGER,bpmAnalyzed REAL)",
		"CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY,trackData BLOB,overviewWaveFormData BLOB,beatData BLOB,quickCues BLOB,loops BLOB)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{StateDir: state, UIDir: t.TempDir(), StreamDir: stream}, NewJobs(Pipeline{}))
	t.Cleanup(func() { endsWithin(t, 30*time.Second, "the service", s.Close) })
	return &cdjBench{T: t, s: s, c: s.cdjStreams, stream: stream, db: db}
}

func TestCDJStreamsStampChangesOnSameCountRenameAndIgnoresPartFiles(t *testing.T) {
	stream := t.TempDir()
	b := newCDJBench(t, t.TempDir(), stream)
	fixed := time.Unix(1700000000, 0)
	setDir := func() {
		if err := os.Chtimes(stream, fixed, fixed); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stream, ".part-991"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stream, "deezer-100.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	setDir()
	before := b.c.stampOf()
	if err := os.Rename(filepath.Join(stream, ".part-991"), filepath.Join(stream, "deezer-200.mp3")); err != nil {
		t.Fatal(err)
	}
	setDir()
	renamed := b.c.stampOf()
	if before == renamed {
		t.Fatal("same-count rename did not change CDJ stamp")
	}
	if err := os.Remove(filepath.Join(stream, "deezer-100.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stream, "deezer-300.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	setDir()
	replaced := b.c.stampOf()
	if renamed == replaced {
		t.Fatal("same-count replacement did not change CDJ stamp")
	}
	if err := os.WriteFile(filepath.Join(stream, ".part-999"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	setDir()
	if got := b.c.stampOf(); got != replaced {
		t.Fatalf("partial download changed stamp: %s != %s", got, replaced)
	}
}

func (b *cdjBench) put(name string, data []byte) {
	b.Helper()
	part := filepath.Join(b.stream, ".part-"+name) // as a download comes in
	if err := os.WriteFile(part, data, 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.Rename(part, filepath.Join(b.stream, name)); err != nil {
		b.Fatal(err)
	}
}

func (b *cdjBench) library() *rekordbox.Library {
	b.c.mu.Lock()
	b.c.looked = time.Time{}
	b.c.mu.Unlock()
	b.c.Library()
	for end := time.Now().Add(30 * time.Second); ; {
		b.c.mu.Lock()
		looking, lib := b.c.looking, b.c.lib
		b.c.mu.Unlock()
		if !looking {
			return lib
		}
		if time.Now().After(end) {
			b.Fatal("the look at the songs does not end")
		}
		time.Sleep(time.Millisecond)
	}
}

const cdjIndex = `{"version":1,"tracks":{
 "soundcloud:77":{"id":"77","service":"soundcloud","title":"Low Tide","artist":"Mara","album":"Shore","duration":24,"bpm":0,"key":"A minor","format":"WAV","path":"soundcloud-77.wav"},
 "netease:5":{"id":"5","service":"netease","title":"雨","artist":"Ye/Lin","duration":24,"bpm":100,"format":"WAV","path":"netease-5.wav"},
 "spotify:abc":{"id":"abc","service":"spotify","title":"Vorbis","artist":"Ogg","duration":24,"format":"OGG","path":"spotify-abc.ogg"}},
 "playlists":{"soundcloud:9":{"id":"9","service":"soundcloud","name":"Friday","trackIds":["77","78"]},"soundcloud:10":{"id":"10","service":"soundcloud","name":"Not here","trackIds":["78"]}}}`

// The unit's streaming songs as a CDJ lists them: every one it can play, by service and list, under a number that stays.
func TestCDJListsTheStreamingSongsOfTheUnit(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	if lib := b.library(); lib != nil {
		t.Fatal("a medium without a song is offered:", lib.Tracks)
	}
	b.put("soundcloud-77.wav", clickWAV(120, 2))
	b.put("spotify-abc.ogg", []byte("OggS and more"))
	time.Sleep(20 * time.Millisecond)
	b.put("netease-5.wav", clickWAV(100, 2))
	lib := b.library()
	if lib == nil || len(lib.Tracks) != 2 {
		t.Fatalf("two songs a CDJ can play are on the unit, it is offered %+v", lib)
	}
	by := map[string]rekordbox.Track{}
	for _, tr := range lib.Tracks {
		by[tr.Title] = tr
	}
	low, rain := by["Low Tide"], by["雨"]
	if low.Artist != "Mara" || low.Album != "Shore" || low.Key != "8A" || low.Duration != 24 || low.FileSize == 0 || filepath.Ext(low.Path) != ".wav" || low.AnalysisPath == "" || low.ID == 0 || low.ID == rain.ID {
		t.Fatalf("%+v", low)
	}
	if rain.BPM != 100 || filepath.Base(rain.Path) != "Ye_Lin - 雨.wav" {
		t.Fatalf("%+v", rain)
	}
	var names []string
	lists := map[string][]uint32{}
	for _, p := range lib.Playlists {
		names = append(names, p.Name)
		lists[p.Name] = p.Tracks
	}
	if want := []string{"All songs on this unit", "NetEase Cloud Music", "SoundCloud", "All on this unit", "Friday"}; !slices.Equal(names, want) {
		t.Fatal(names)
	}
	if got := lists["All songs on this unit"]; !slices.Equal(got, []uint32{rain.ID, low.ID}) { // what came last is at the top
		t.Fatal(got)
	}
	if !slices.Equal(lists["Friday"], []uint32{low.ID}) {
		t.Fatal(lists["Friday"])
	}
	if again := b.library(); again != lib {
		t.Fatal("nothing changed, and the CDJs get a new library")
	}
	if got := b.c.SongOf(filepath.Join(stream, "soundcloud-77.wav")); got != low.ID {
		t.Fatalf("the song a deck plays is not named: %d", got)
	}
	a, err := b.c.Open(low.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 4)
	if n, err := a.ReadAt(head, 0, 0); n != 4 || err != nil || string(head) != "RIFF" || a.Size() != low.FileSize {
		t.Fatal(n, err, a.Size())
	}
	a.(*cdjFile).Close()
	ids := func(lib *rekordbox.Library) map[string]uint32 {
		out := map[string]uint32{}
		for _, p := range lib.Playlists {
			out[p.Name] = p.ID
		}
		return out
	}
	before := ids(lib)
	if err := os.Remove(filepath.Join(stream, "netease-5.wav")); err != nil {
		t.Fatal(err)
	}
	if lib = b.library(); len(lib.Tracks) != 1 || lib.Tracks[0].ID != low.ID {
		t.Fatalf("a song that is gone stays in the list: %+v", lib.Tracks)
	}
	if now := ids(lib); now["Friday"] != before["Friday"] || now["SoundCloud"] != before["SoundCloud"] || now["Friday"] == 0 {
		t.Fatalf("the CDJ has a list open and gets another one when it scrolls: %v, before %v", now, before)
	}
	// After a restart the song has the same number: a CDJ remembers songs by it.
	other := newCDJBench(t, state, stream)
	if lib = other.library(); lib.Tracks[0].ID != low.ID {
		t.Fatalf("the song's number went from %d to %d with a restart", low.ID, lib.Tracks[0].ID)
	}
}

// SoundCloud and Beatport give AAC in pieces, which our downloads keep as they came and call .mp4. A CDJ gets it as the .m4a that it knows,
// with a table of all packets at the start; an .mp4 that is no song stays away.
func TestACDJGetsAACThatCameInPieces(t *testing.T) {
	pieces, err := os.ReadFile("../deemixclient/testdata/pieces.mp4")
	if err != nil {
		t.Fatal(err)
	}
	state, stream := t.TempDir(), t.TempDir()
	index := strings.ReplaceAll(cdjIndex, "soundcloud-77.wav", "soundcloud-77.mp4")
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	b.put("soundcloud-77.mp4", pieces)
	b.put("netease-5.wav", clickWAV(100, 2))
	b.put("soundcloud-78.mp4", pieces[:len(pieces)-3000]) // a piece is missing
	lib := b.library()
	if lib == nil || len(lib.Tracks) != 2 {
		t.Fatalf("%+v", lib)
	}
	low := lib.Tracks[slices.IndexFunc(lib.Tracks, func(tr rekordbox.Track) bool { return tr.Title == "Low Tide" })]
	if filepath.Ext(low.Path) != ".m4a" {
		t.Fatal(low.Path)
	}
	a, err := b.c.Open(low.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer a.(*cdjFile).Close()
	file := make([]byte, a.Size()+10)
	n, err := a.ReadAt(file, 0, 0)
	if int64(n) != low.FileSize || n < 30000 || err != io.EOF || bytes.Contains(file, []byte("moof")) {
		t.Fatalf("%d bytes and %v, the list says %d", n, err, low.FileSize)
	}
	info, err := compat.AudioHeaderReader(bytes.NewReader(file), int64(n), low.Path)
	if err != nil || info.Format != "aac" || info.SampleRate != 44100 || info.Duration < 12 || info.Duration > 12.1 || info.StartOffsetSamples != 0 {
		t.Fatalf("%+v %v", info, err)
	}
	if got := b.c.SongOf(filepath.Join(stream, "soundcloud-77.mp4")); got != low.ID {
		t.Fatal("the song a deck plays is not named")
	}
}

func cdjWave(a *rekordbox.Analysis, tag string) *rekordbox.Waveform {
	if a == nil {
		return nil
	}
	for i := range a.Waveforms {
		if a.Waveforms[i].Tag == tag {
			return &a.Waveforms[i]
		}
	}
	return nil
}

// A song that Engine never analysed gets its waveform and its grid here once a player takes it, one that Engine has analysed keeps
// Engine's grid, and both are there without a new start.
func TestCDJGetsACompleteStreamingSong(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	b.put("soundcloud-77.wav", clickWAV(120, 24))
	lib := b.library()
	id := lib.Tracks[0].ID
	if a := b.c.Analysis(id, 0); a != nil {
		t.Fatal("something is there before anything was made")
	}
	b.c.Loading(id, 0)
	var a *rekordbox.Analysis
	for end := time.Now().Add(20 * time.Second); (a == nil || len(cdjWaveData(a)) == 0) && time.Now().Before(end); {
		a = b.c.Analysis(id, 700*time.Millisecond)
	}
	detail := cdjWave(a, "PWV7")
	if detail == nil || len(detail.Data) < 3*150*23 || len(detail.Data) > 3*150*25 {
		t.Fatalf("no scrolling waveform of the song: %v", detail)
	}
	loud := func(second float64) (m byte) { // the kick, and the quiet before the next one
		at := 3 * int(second*150)
		for _, v := range detail.Data[at : at+12] {
			m = max(m, v)
		}
		return m
	}
	if on, off := loud(10.0), loud(10.4); on < 60 || off > on/3 {
		t.Fatalf("a beat cannot be seen in the waveform: %d on the beat, %d beside it", on, off)
	}
	for end := time.Now().Add(40 * time.Second); len(a.Beats) == 0 && time.Now().Before(end); {
		a = b.c.Analysis(id, 700*time.Millisecond)
	}
	if len(a.Beats) < 40 || math.Abs(a.Beats[8].BPM-120) > 0.05 {
		t.Fatalf("no beat grid of the song: %d beats, %+v", len(a.Beats), a.Beats[:min(len(a.Beats), 3)])
	}
	if at := a.Beats[8].TimeMS % 500; at > 15 && at < 485 {
		t.Fatalf("the grid is %d ms off the kick", at)
	}
	if tr := b.library().Tracks[0]; math.Abs(tr.BPM-120) > 0.05 {
		t.Fatalf("the list does not show the tempo that was found: %v", tr.BPM)
	}
	if again := b.c.Analysis(id, 0); again != a {
		t.Fatal("the same analysis came anew: the exporter would make all its answers again")
	}
	// The DJ loads it on a deck: Engine's own analysis counts from then on.
	res := &analyzer.Result{SampleRate: 44100, TotalSamples: 24 * 44100, Duration: 24, BPM: 121, Overview: make([]analyzer.WavePoint, 1024), OverviewSamplesPerEntry: 24 * 44100 / 1024.0,
		Beatgrid: []analyzer.BeatMarker{{SampleOffset: 0, BeatNumber: 0, NumBeats: 48}, {SampleOffset: 48 * 60 / 121.0 * 44100, BeatNumber: 48}}}
	track, overview, beats, err := analyzer.PerformanceBlobs(res)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec("INSERT INTO Track(id,uri,path,title,artist) VALUES(1,'streaming://TIDAL/Track/1','','Low Tide','Mara')"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec("INSERT INTO PerformanceData VALUES(1,?,?,?,NULL,NULL)", track, overview, beats); err != nil {
		t.Fatal(err)
	}
	b.c.mu.Lock()
	b.c.kept[id].at = time.Time{} // some seconds later
	b.c.mu.Unlock()
	if a = b.c.Analysis(id, 0); len(a.Beats) < 40 || math.Abs(a.Beats[8].BPM-121) > 0.05 {
		t.Fatalf("Engine's own grid is not what the CDJ gets: %+v", a.Beats[:min(len(a.Beats), 3)])
	}
	if w := cdjWave(a, "PWV7"); w == nil || !bytes.Equal(w.Data, detail.Data) {
		t.Fatal("the fine waveform went away with Engine's grid")
	}
	// All of it is there at once after a restart.
	other := newCDJBench(t, state, stream)
	other.library()
	if a = other.c.Analysis(id, 0); a == nil || len(a.Beats) < 40 || len(cdjWaveData(a)) == 0 {
		t.Fatal("after a restart the song has to be analysed again")
	}
	// Another file under the same song: nothing of the old one is shown.
	other.put("soundcloud-77.wav", clickWAV(140, 12))
	other.library()
	if a = other.c.Analysis(id, 0); a != nil {
		t.Fatal("the waveform of another file is shown")
	}
}

func cdjWaveData(a *rekordbox.Analysis) []byte {
	if w := cdjWave(a, "PWV7"); w != nil {
		return w.Data
	}
	return nil
}

// The exporter runs while New still sets the service up, and asks for the songs at once. Nothing of the half built service may be read then.
func TestTheSongsAreNotLookedForInAHalfBuiltService(t *testing.T) {
	s := &Server{closed: make(chan struct{})} // no store, no gateway, no jobs: a look would end here
	c := newCDJStreams(s)
	for range 3 {
		if c.Library() != nil || c.SongOf("/data/a.mp3") != 0 || c.Cover(1) != nil || c.Analysis(1, 0) != nil {
			t.Fatal("a song before there is one")
		}
		c.Opened(1, 0)
		c.Loading(1, 0)
		if _, err := c.Open(1); err == nil {
			t.Fatal("a file before there is one")
		}
	}
	c.mu.Lock()
	looked := c.looking || !c.looked.IsZero()
	c.mu.Unlock()
	if looked {
		t.Fatal("a look at the songs began before the service was built")
	}
	close(s.closed)
	c.close()
	if b := newCDJBench(t, t.TempDir(), t.TempDir()); !b.c.open.Load() {
		t.Fatal("New is done, and the songs are never looked for")
	}
}

// Turn Off and an update end the service while a song is being analysed for a CDJ, and the card with the song does not answer any more.
func TestTurnOffDoesNotWaitForACardThatDoesNotAnswer(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	b.put("soundcloud-77.wav", clickWAV(120, 2))
	id := b.library().Tracks[0].ID
	song := filepath.Join(stream, "soundcloud-77.wav")
	if err := os.Remove(song); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(song, 0o600); err != nil { // who opens it waits until somebody writes
		t.Skip("no pipe here:", err)
	}
	b.c.mu.Lock()
	b.c.looked = time.Now().Add(time.Hour)
	b.c.mu.Unlock()
	b.c.Loading(id, 0)
	time.Sleep(200 * time.Millisecond)
	b.c.mu.Lock()
	busy := b.c.active == id
	b.c.mu.Unlock()
	if !busy {
		t.Fatal("the song is not being analysed: this test tests nothing")
	}
	done := make(chan struct{})
	go func() { b.s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the service does not end while the card does not answer")
	}
	if w, err := os.OpenFile(song, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		w.Close() // and lets go of what still waits there
	}
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the service does not end after the card has answered either")
	}
}

// What was made for a song lies on a card that takes long to answer. Every packet that a CDJ gets asks for the songs: none of them waits
// for the card.
func TestTheCDJsDoNotWaitForASlowCard(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	b.put("soundcloud-77.wav", clickWAV(120, 2))
	lib := b.library()
	id := lib.Tracks[0].ID
	slow := b.c.madePath(id)
	if err := os.MkdirAll(filepath.Dir(slow), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(slow, 0o600); err != nil { // who opens it waits until somebody writes
		t.Skip("no pipe here:", err)
	}
	answer := func() {
		w, err := os.OpenFile(slow, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		for end := time.Now().Add(5 * time.Second); err != nil && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			w, err = os.OpenFile(slow, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		}
		if err == nil {
			w.Close()
		}
	}
	answerUntil := func(done <-chan struct{}, what string) {
		t.Helper()
		for range 70 { // twenty seconds
			go answer()
			select {
			case <-done:
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
		t.Fatalf("the card answers, and %s does not end", what)
	}
	for what, reads := range map[string]func(){
		"a look at the songs":   func() { b.c.look() },
		"a song that is loaded": func() { b.c.Analysis(id, 0) },
	} {
		b.c.mu.Lock()
		clear(b.c.facts)
		clear(b.c.made)
		b.c.order, b.c.stamp, b.c.looked, b.c.looking = nil, "", time.Now(), true
		b.c.mu.Unlock()
		done := make(chan struct{})
		go func() { reads(); close(done) }()
		time.Sleep(150 * time.Millisecond) // it is at the card now
		select {
		case <-done:
			t.Fatal(what, "did not ask the card: this test tests nothing")
		default:
		}
		asked := make(chan *rekordbox.Library, 1)
		go func() { asked <- b.c.Library() }()
		select {
		case got := <-asked:
			if got == nil || len(got.Tracks) != 1 {
				t.Error("the songs are gone meanwhile")
			}
		case <-time.After(time.Second):
			t.Error("the CDJs wait for the card during", what)
		}
		answerUntil(done, what)
	}
	go b.c.Loading(id, 0)
	time.Sleep(150 * time.Millisecond) // the worker is at the card again, and the service ends all the same
	ended := make(chan struct{})
	go func() { b.s.Close(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the service does not end while the card does not answer")
	}
	answerUntil(ended, "the end of the service") // and lets go of what still waits there
}

// The service does not wait for a worker that a card holds up. When the card answers after all, that one writes nothing to it any more.
func TestNothingIsWrittenAfterTheEndOfTheService(t *testing.T) {
	state, stream := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(state, offlineLibraryFile), []byte(cdjIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newCDJBench(t, state, stream)
	b.put("soundcloud-77.wav", clickWAV(120, 2))
	song := b.c.song(b.library().Tracks[0].ID)
	made := &cdjMade{Size: song.size, Mod: song.mod.UnixNano(), Bins: make([]byte, 3000), PerSecond: 105}
	endsWithin(t, 30*time.Second, "the service", b.s.Close)
	b.c.keep(song, made)
	if _, err := os.Stat(b.c.madePath(song.id)); !os.IsNotExist(err) {
		t.Fatal("written after the end:", err)
	}
}
