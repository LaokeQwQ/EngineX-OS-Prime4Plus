package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const partsKey = "k-0123456789ab" // a load of file k

// partsSource is a player whose worker is still at the detail waveform of deck 1's track, 100 s long.
func partsSource(t *testing.T) (*Server, *shadowSourceEntry, *httptest.Server) {
	t.Helper()
	a := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	t.Cleanup(func() { a.Close() })
	asset := testDisplayAsset()
	asset.Key, asset.DurationMS, asset.DetailPending = partsKey, 100000, true
	asset.Overview = enginedb.DisplayWave{Bands: bytes.Repeat([]byte{90, 60, 30}, 1000), SamplesPerBin: 4410}
	e := &shadowSourceEntry{asset: asset, path: "/p.m4a", key: "k", req: partsKey, working: true, at: time.Now()}
	a.shadow.sourceDisplay.entries = map[string]*shadowSourceEntry{"k": e}
	a.shadow.own = []deckState{{Deck: 1, Key: partsKey, Path: "/p.m4a"}}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return a, e, srv
}

// A linked unit that draws the source's waveform itself (a console's Line In view, All CDJ Mode) shows it picture by
// picture while the source is still reading the file (#433: minutes of "Waiting for source analysis").
func TestShadowDetailWaveformComesPictureByPicture(t *testing.T) {
	a, e, srv := partsSource(t)
	b := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer b.Close()
	u, _ := url.Parse(srv.URL)
	b.shadow.peerPort, _ = strconv.Atoi(u.Port())
	p := peerDeck{deckState: deckState{Deck: 1, Key: partsKey, DurationMS: 100000}, ip: "127.0.0.1", at: time.Now()}
	look := func(what string, ok func(deckState, *shadowDisplayEntry) bool) (deckState, *shadowDisplayEntry) {
		t.Helper()
		for deadline := time.Now().Add(6 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			p.at = time.Now()
			d, en := b.peerDisplayDeck(p, 1, time.Now())
			if ok(d, en) {
				return d, en
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: never; deck %+v", what, d)
			}
		}
	}
	d, en := look("the overview", func(_ deckState, en *shadowDisplayEntry) bool { return en != nil })
	if d.DisplayTiles != 0 || d.DisplayDetail || en.asset.Waveform != nil {
		t.Fatalf("before the first picture: %+v", d)
	}
	ticker := &shadowSourceTicker{s: a, job: e, key: "k"}
	full := bytes.Repeat([]byte{200, 100, 50}, 10500) // 105 a second
	ticker.Part(44100, 420, full[:3*2048])
	b.shadow.mu.Lock()
	ver := b.shadow.ver
	b.shadow.mu.Unlock()
	d, en = look("the first picture", func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayTiles == 1 })
	if d.DisplayDetail || en.asset.Waveform == nil || len(en.tiles) != 6 || len(en.asset.Waveform.Bands) != len(full) {
		t.Fatalf("one picture of the track: %+v, %d tiles", d, len(en.tiles))
	}
	b.shadow.mu.Lock()
	woke := b.shadow.ver != ver
	b.shadow.mu.Unlock()
	if !woke {
		t.Fatal("the receiving screen is not told of the picture")
	}
	ticker.Part(44100, 420, full[:3*3*2048])
	look("three pictures", func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayTiles == 3 })
	a.shadow.sourceDisplay.mu.Lock()
	done := *e.asset
	done.DetailPending, done.Detail, done.DetailSource = false, true, "source-envelope"
	done.Waveform = &enginedb.DisplayWave{Bands: full, SamplesPerBin: 420}
	e.asset, e.part, e.working = &done, nil, false
	a.shadow.sourceDisplay.mu.Unlock()
	d, en = look("the whole waveform", func(d deckState, _ *shadowDisplayEntry) bool { return d.DisplayDetail })
	if d.DisplayTiles != 0 || en.tilesReady != 6 {
		t.Fatalf("finished: %+v, %d ready", d, en.tilesReady)
	}
}

// A receiver of an older build never asks again for a picture it has: it gets none before all are there.
func TestShadowDetailPartsOnlyForThoseWhoAsk(t *testing.T) {
	a, e, _ := partsSource(t)
	(&shadowSourceTicker{s: a, job: e, key: "k"}).Part(44100, 420, bytes.Repeat([]byte{200, 100, 50}, 2048))
	get := func(q string) (v shadowDisplayAsset) {
		t.Helper()
		r := httptest.NewRequest("GET", "/peer/decks/1/display?key="+partsKey+q, nil)
		r.SetPathValue("n", "1")
		w := httptest.NewRecorder()
		a.peerDisplayGet(w, r)
		if w.Code != 200 {
			t.Fatalf("display%s: %d %s", q, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := get(""); v.Part != nil || v.Waveform != nil || !v.DetailPending {
		t.Fatalf("an older receiver: %+v", v)
	}
	if v := get("&part=1"); v.Part == nil || len(v.Part.Bands) != 3*2048 || math.Abs(v.Part.SamplesPerBin-420) > 1e-6 {
		t.Fatalf("a receiver that asks: %v", v.Part != nil)
	}
}

// The worker takes a quarter of its core beside a deck that plays, a tenth beside one that loads its track, and four
// fifths while none does.
func TestShadowSourceWorksFasterWhileNoDeckPlays(t *testing.T) {
	a, _, _ := partsSource(t)
	share := func(set func(*deckState)) float64 {
		a.shadow.mu.Lock()
		a.shadow.own = []deckState{{Deck: 1, Key: partsKey, Path: "/p.m4a"}, {Deck: 3}}
		set(&a.shadow.own[1])
		a.shadow.mu.Unlock()
		burst, rest := a.shadow.sourcePace()
		return float64(burst) / float64(burst+rest)
	}
	idle, playing, loading := share(func(*deckState) {}), share(func(d *deckState) { d.Playing = true }), share(func(d *deckState) { d.SongLoading = true })
	if idle < 0.75 || playing > 0.25 || loading > 0.1 {
		t.Fatalf("the worker's share of its core: %.2f with resting decks, %.2f beside a playing one, %.2f beside a loading one", idle, playing, loading)
	}
}

// A track the source's Engine still analyses has no row to read yet, but its audio is there: the other unit gets the
// waveform of it, and the finished analysis adds grid and overview to the same waveform. A file that was still coming
// in on the first look (a stream) is read again.
func TestShadowSourceGivesTheWaveformBeforeTheAnalysis(t *testing.T) {
	_, root, db := testlibrary.Create(t)
	path := filepath.Join(root, "Contents/song.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	wav := testaudio.WAV(testaudio.Song(4))
	for name, first := range map[string][]byte{"whole": wav, "still coming in": wav[:len(wav)/3]} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, first, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`DELETE FROM Track WHERE filename='song.wav'`); err != nil {
				t.Fatal(err)
			}
			s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
			defer s.Close()
			s.shadow.mediaRoot = filepath.Dir(root)
			busy, done := false, true
			d := deckState{Deck: 1, Key: "early-0123456789ab", Path: path, Title: "Early", Analysed: &busy, SampleRate: testaudio.Rate, TotalFrames: 4 * testaudio.Rate}
			s.shadow.own = []deckState{d}
			ask := func(gen string) (*shadowDisplayAsset, error) {
				return s.sourceDisplayAssetForDeck(context.Background(), d, d.Key, gen, true)
			}
			older := d
			older.Analysed = nil
			if _, err := s.sourceDisplayAssetForDeck(context.Background(), older, d.Key, "", true); err == nil {
				t.Fatal("a track nothing is known of has display data")
			}
			a, err := ask("")
			if err != nil || a.Title != "Early" || len(a.Beats) != 0 || a.DurationMS != 4000 {
				t.Fatalf("while the Engine analyses: %v", err)
			}
			sent := *a // the check rounds what it is given; the source keeps its own
			if err := validateDisplayAsset(&sent, d.Key); err != nil {
				t.Fatalf("the other unit refuses it: %v", err)
			}
			finished := func(gen string) *shadowDisplayAsset {
				t.Helper()
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					a, err := ask(gen)
					if err != nil {
						t.Fatal(err)
					}
					if !a.DetailPending {
						return a
					}
					if time.Now().After(deadline) {
						t.Fatal("no waveform")
					}
				}
			}
			if name == "whole" {
				if a = finished(""); !a.Detail || len(a.Waveform.Bands)/3 != 4*105 {
					t.Fatalf("before the analysis: detail %t", a.Detail)
				}
			} else {
				time.Sleep(100 * time.Millisecond)
				if a, _ = ask(""); !a.DetailPending || a.Detail {
					t.Fatalf("a third of the file taken for the track: detail %t, pending %t", a.Detail, a.DetailPending)
				}
			}
			// The analysis is there, and the file is whole.
			if err := os.WriteFile(path, wav, 0600); err != nil {
				t.Fatal(err)
			}
			p, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 4, SampleRate: testaudio.Rate}, &rekordbox.Analysis{
				Beats:     []rekordbox.Beat{{TimeMS: 250, BPM: 120, Number: 1}, {TimeMS: 750, BPM: 120, Number: 2}},
				Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{100, 50, 25}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(`INSERT INTO Track(path,filename,bpmAnalyzed,isAnalyzed) VALUES('../Contents/song.wav','song.wav',120,1)`); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=(SELECT id FROM Track WHERE filename='song.wav')`, p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
				t.Fatal(err)
			}
			d.Analysed = &done
			if a, err = ask("0123456789abcdef"); err != nil || len(a.Beats) != 2 || (name == "whole" && (a.DetailPending || !a.Detail)) {
				t.Fatalf("with the analysis: %v, %d beats", err, len(a.Beats))
			}
			if a = finished("0123456789abcdef"); !a.Detail || len(a.Waveform.Bands)/3 != 4*105 || len(a.Beats) != 2 {
				t.Fatalf("with the analysis: detail %t, %d beats", a.Detail, len(a.Beats))
			}
		})
	}
}

// Engine mode: the copy waits for the source's analysis, and the lane shows the source's waveform meanwhile, as far as
// the source has it.
func TestShadowCoverShowsTheSourcesWaveformWhileItAnalyses(t *testing.T) {
	src := newTimedPeer(t, []byte("AUDIO"))
	var asked []string
	inner := src.Config.Handler
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/decks/1/display" {
			inner.ServeHTTP(w, r)
			return
		}
		src.mu.Lock()
		asked = append(asked, r.URL.RawQuery)
		src.mu.Unlock()
		a := testDisplayAsset()
		a.Key, a.DurationMS, a.DetailPending, a.Beats = r.URL.Query().Get("key"), 100000, true, nil
		a.Overview = enginedb.DisplayWave{Bands: make([]byte, 3*1000), SamplesPerBin: 4410}
		a.Part = &enginedb.DisplayWave{Bands: bytes.Repeat([]byte{200, 100, 50}, 2048), SamplesPerBin: 420}
		_ = json.NewEncoder(w).Encode(a)
	}))
	t.Cleanup(front.Close)
	s, source := timedReceiver(t, src)
	u, _ := url.Parse(front.URL)
	s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	source(false, "")
	d := until(t, func() deckState { return timedDeck(t, s) }, "the first picture", func(d deckState) bool { return d.DisplayTiles == 1 })
	if d.Path != "" || !d.Loading || d.Error != shadowAnalysing || d.DisplayOnly || d.DisplayTrack == "" {
		t.Fatalf("the lane of a track the source analyses: %+v", d)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(asked) == 0 || strings.Contains(asked[0], "detail=0") {
		t.Fatalf("asked the source: %v", asked)
	}
}

// The finished analysis and a grid edit change a lane's key, not its track: the QML keeps the picture on that.
func TestShadowDisplayTrackOutlivesTheGrid(t *testing.T) {
	p := peerDeck{deckState: deckState{Deck: 1, Key: "a-0123456789ab"}, ip: "192.0.2.7"}
	q, other := p, p
	q.GridGen, other.Key = "0123456789abcdef", "a-0123456789ac"
	if displayTrackKey(p) == displayTrackKey(q) || displayTrack(p) != displayTrack(q) || displayTrack(p) == displayTrack(other) || displayTrack(peerDeck{}) != "" {
		t.Fatalf("%s %s %s", displayTrack(p), displayTrack(q), displayTrack(other))
	}
}
