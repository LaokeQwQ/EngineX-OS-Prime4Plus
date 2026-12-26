package webui

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// A DJ loads a streamed track for the first time and plays it at once: the reading comes while the deck plays and is kept for the next
// load. That load can be the same track on the same deck, and then the UI names no track (the deck's uri did not change): it says that
// the deck loads, and then what it does. A deck that plays when the load ends keeps its level.
func TestTrackGainOfTheSameTrackLoadedAgain(t *testing.T) {
	f := newStreamedGainFix(t)
	audio := f.streamed(t, 541, -9)
	f.busy.Store(true)
	f.s.enqueueStreamOverviewStep(541, "deezer", audio, "streaming://TIDAL/Track/541", "stream")
	for deck := 1; deck <= 2; deck++ {
		f.load(t, deck, 541)
		f.play(t, deck, trackGainPlaying)
	}
	f.busy.Store(false)
	f.waitPass(t, 541, audio)
	for deck := 1; deck <= 2; deck++ {
		if flags, _, _, _ := tgFeed(t, deck-1); flags&trackGainValid != 0 {
			t.Fatalf("deck %d plays and its level changed", deck)
		}
		f.play(t, deck, trackGainStopped)
		f.add(time.Second)
		f.play(t, deck, trackGainLoading)
		f.add(time.Second)
	}
	f.play(t, 1, trackGainStopped)
	f.play(t, 2, trackGainPlaying)
	if flags, _, _, _ := tgFeed(t, 0); flags&trackGainValid == 0 {
		t.Error("the track was loaded again and still has no gain")
	}
	f.answer(t, 1, 2.5)
	if st := tgStatus(t, f.base, 1); st.State != trackGainStateMeasured {
		t.Errorf("the header after the second load: %+v", st)
	}
	if flags, _, _, _ := tgFeed(t, 1); flags&trackGainValid != 0 {
		t.Error("the level of a deck that plays changed")
	}
}

// Two loads on one deck, the first of a file whose library is busy for a moment: its answer is ready after the second load's and must not
// land on the deck, nor take the second track's reading away from it.
func TestTrackGainOfAnEarlierLoadThatAnswersLate(t *testing.T) {
	f := newTgFix(t, nil)
	f.gate.Store(true)
	db, err := sql.Open("sqlite", filepath.Join(f.vol, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := analyzer.RecordOwnFileLoudness("streamed-tidal", 551, analyzer.FileLoudness{LUFS: -5, PeakDB: 0}, analyzer.FileStamp{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	first := make(chan int, 1)
	go func() {
		resp, err := http.Post(f.srv.URL+"/v1/enginex/trackgain?deck=1&line=0&play=0&"+tgByID(1), "", nil)
		if err != nil {
			first <- 0
			return
		}
		resp.Body.Close()
		first <- resp.StatusCode
	}()
	time.Sleep(60 * time.Millisecond)
	r := f.post(t, "deck=1&line=0&play=0&uri="+url.QueryEscape("streaming://TIDAL/Track/551"))
	if !r.Known || r.LUFS != -5 {
		t.Fatalf("the second load: %+v", r)
	}
	if _, err := db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if code := <-first; code != 200 {
		t.Fatalf("the first load: %d", code)
	}
	if flags, _, lufs, _ := tgFeed(t, 0); flags&trackGainValid == 0 || lufs != -5 {
		t.Errorf("the deck holds the second track and has %.2f LUFS (flags %d), want -5", lufs, flags)
	}
	trackGainState.Lock()
	key := trackGainState.key[0]
	trackGainState.Unlock()
	if key != (trackGainKey{"streamed-tidal", 551}) {
		t.Errorf("the deck waits for the readings of %+v", key)
	}
}

// What reading along may not do to an answer of TIDAL's: hold it back, cut it or change a byte or a header, whatever way it is packed.
func TestTidalsAnswerPassesUntouched(t *testing.T) {
	answer := `{"trackId":77640617,"manifest":"` + strings.Repeat("QUJD", 4000) + `","trackReplayGain":-9,"trackPeakAmplitude":0.9}`
	packed := func() []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		io.WriteString(z, answer)
		z.Close()
		return b.Bytes()
	}()
	for _, tc := range []struct {
		name, accept, encoding string
		body                   []byte
		length, drip, cut      bool
		read                   bool
	}{
		{name: "packed though not asked", accept: "identity", encoding: "gzip", body: packed, length: true, read: true},
		{name: "packed another way than offered", accept: "identity", encoding: "br", body: []byte("\x1b\x03\x00brotli, say"), length: true},
		{name: "says gzip and is not", accept: "gzip", encoding: "gzip", body: []byte(answer), length: true},
		{name: "gzip cut short inside", accept: "gzip", encoding: "gzip", body: packed[:len(packed)/2], length: true},
		{name: "longer than what is read", accept: "identity", body: append([]byte(`{"x":"`+strings.Repeat("y", maxListBytes+4096)+`",`), answer[1:]...)},
		{name: "a slow line", accept: "identity", body: []byte(answer), drip: true, read: true},
		{name: "a line that breaks", accept: "identity", body: []byte(answer), length: true, cut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(sent)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("ETag", `"x1"`)
				if tc.encoding != "" {
					w.Header().Set("Content-Encoding", tc.encoding)
				}
				if tc.length {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)))
				}
				switch {
				case tc.drip:
					for len(tc.body) > 0 {
						n := min(len(tc.body), 4000)
						w.Write(tc.body[:n])
						w.(http.Flusher).Flush()
						tc.body = tc.body[n:]
						time.Sleep(60 * time.Millisecond)
					}
				case tc.cut:
					w.Write(tc.body[:len(tc.body)/2])
					panic(http.ErrAbortHandler)
				default:
					w.Write(tc.body)
				}
			}))
			t.Cleanup(up.Close)
			want := bytes.Clone(tc.body)
			uiDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("lang=en\nsources=tidal\nscope=tidal\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f := newStreamedGainFix(t, func(cfg *Config) { cfg.TidalAPIURL, cfg.TidalAuthURL, cfg.UIDir = up.URL, up.URL, uiDir })
			if err := f.s.tidal.saveRealAuth(tidalAuth{AccessToken: "good", RefreshToken: "grant"}); err != nil {
				t.Fatal(err)
			}
			deck := httptest.NewServer(http.HandlerFunc(f.s.tidal.ServeHTTP))
			t.Cleanup(deck.Close)
			req, _ := http.NewRequest(http.MethodGet, deck.URL+"/v1/tracks/77640617/playbackinfopostpaywall?playbackmode=STREAM", nil)
			req.Header.Set("Authorization", "Bearer enginex")
			req.Header.Set("Accept-Encoding", tc.accept)
			resp, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			first := make([]byte, 1000)
			n, err := io.ReadFull(resp.Body, first[:min(len(first), len(want))])
			if err != nil {
				t.Fatal(err)
			}
			if tc.drip {
				select {
				case <-sent:
					t.Error("the first bytes came after TIDAL's last")
				default:
				}
			}
			rest, err := io.ReadAll(resp.Body)
			got := append(first[:n:n], rest...)
			if tc.cut {
				if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("Engine is not told that the answer broke off: %v", err)
				}
				want = want[:len(want)/2]
			} else if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("Engine got %d bytes, TIDAL sent %d, or they differ", len(got), len(want))
			}
			if resp.Header.Get("Content-Encoding") != tc.encoding || resp.Header.Get("ETag") != `"x1"` || tc.length && resp.ContentLength != int64(len(tc.body)) {
				t.Errorf("the headers: %v, length %d", resp.Header, resp.ContentLength)
			}
			f.s.streamOvWG.Wait()
			if _, ok := trackGainReading(trackGainKey{"streamed-tidal", 77640617}, ""); ok != tc.read {
				t.Errorf("a level is kept: %t, want %t", ok, tc.read)
			}
		})
	}
}
