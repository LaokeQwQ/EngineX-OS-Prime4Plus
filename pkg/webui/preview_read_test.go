package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// An MP3 is brought into memory whole, because Engine reads it whole before the first sound; of the other formats only what they
// are opened with: more would only hold the preview up.
func TestPreviewPartsAreWhatEngineReadsBeforeTheFirstSound(t *testing.T) {
	const kb = 1 << 10
	box := func(kind string, size int) []byte {
		b := make([]byte, size)
		binary.BigEndian.PutUint32(b, uint32(size))
		copy(b[4:], kind)
		return b
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	long := box("mdat", 600*kb) // the 64-bit form of a size
	binary.BigEndian.PutUint32(long, 1)
	binary.BigEndian.PutUint64(long[8:], 600*kb)
	broken := box("mdat", 600*kb)
	binary.BigEndian.PutUint32(broken, 900*kb)
	head := [2]int64{0, 256 * kb}
	for _, c := range []struct {
		name, ext string
		data      []byte
		want      [][2]int64
	}{
		{"an MP3", ".mp3", make([]byte, 700*kb), [][2]int64{{0, 700 * kb}}},
		{"nothing in it", ".mp3", nil, [][2]int64{{0, 0}}},
		{"a WAV", ".wav", make([]byte, 700*kb), [][2]int64{head}},
		{"an OGG, its last page tells the length", ".ogg", make([]byte, 700*kb), [][2]int64{head, {700*kb - 65307, 700 * kb}}},
		{"a short OGG", ".ogg", make([]byte, 270*kb), [][2]int64{head, {256 * kb, 270 * kb}}},
		{"a short FLAC", ".flac", make([]byte, 300), [][2]int64{{0, 300}}},
		{"an M4A, its index at the end", ".m4a", join(box("ftyp", 32), box("mdat", 600*kb), box("moov", 42*kb), box("free", 8)), [][2]int64{head, {600*kb + 32, 642*kb + 32}}},
		{"the same with a 64-bit size", ".mp4", join(box("ftyp", 32), long, box("moov", 42*kb), box("free", 8)), [][2]int64{head, {600*kb + 32, 642*kb + 32}}},
		{"an M4A, its index first", ".m4a", join(box("ftyp", 32), box("moov", 42*kb), box("mdat", 600*kb)), [][2]int64{head}},
		{"an index that reaches out of the head", ".m4a", join(box("ftyp", 32), box("moov", 300*kb), box("mdat", 600*kb)), [][2]int64{head, {256 * kb, 300*kb + 32}}},
		{"a cut M4A", ".m4a", broken, [][2]int64{head}},
		{"no boxes at all", ".m4a", make([]byte, 700*kb), [][2]int64{head}},
	} {
		if got := previewParts(bytes.NewReader(c.data), int64(len(c.data)), c.ext); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPreviewReadAnswersAndStops(t *testing.T) {
	dir := t.TempDir()
	song, text := filepath.Join(dir, "a b%20c.MP3"), filepath.Join(dir, "notes.txt")
	for _, f := range []string{song, text} {
		if err := os.WriteFile(f, make([]byte, 3<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{}
	ask := func(from, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/preview/read", strings.NewReader(body))
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		s.handlePreviewRead(w, r)
		return w
	}
	const deck = "127.0.0.1:4000"
	for _, c := range []struct {
		name, from, body string
		code             int
		want             string
	}{
		{"the deck's own row", deck, `{"path":"` + song + `"}`, http.StatusOK, `"ok":true`},
		{"a file that is gone still answers, so Engine can say so", deck, `{"path":"` + song + `x.mp3"}`, http.StatusOK, `"ok":false`},
		{"not a track", deck, `{"path":"` + text + `"}`, http.StatusOK, `"ok":false`},
		{"not a full path", deck, `{"path":"a.mp3"}`, http.StatusOK, `"ok":false`},
		{"a folder", deck, `{"path":"` + dir + `"}`, http.StatusOK, `"ok":false`},
		{"no JSON", deck, `x`, http.StatusBadRequest, ""},
		{"another device", "192.0.2.7:4000", `{"path":"` + song + `"}`, http.StatusForbidden, ""},
	} {
		if w := ask(c.from, c.body); w.Code != c.code || !strings.Contains(strings.ReplaceAll(w.Body.String(), " ", ""), c.want) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := readForPreview(ctx, song, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("a preview nobody waits for any more was read on: %v", err)
	}
}

// tapAnother taps the preview of another track while this one is being read.
type tapAnother struct {
	context.Context
	asked int
	tap   func()
}

func (c *tapAnother) Err() error {
	if c.asked++; c.asked == 3 {
		c.tap()
	}
	return c.Context.Err()
}

// Qt keeps the connection of a request that was cut off until the answer, and it has six: a preview nobody waits for has to end by itself.
func TestANewerPreviewEndsTheReadBeforeIt(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.mp3"), filepath.Join(dir, "second.mp3")
	for _, f := range []string{first, second} {
		if err := os.WriteFile(f, make([]byte, 40<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{}
	ask := func(ctx context.Context, path string) string {
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/preview/read", strings.NewReader(`{"path":"`+path+`"}`)).WithContext(ctx)
		r.RemoteAddr = "127.0.0.1:4000"
		w := httptest.NewRecorder()
		s.handlePreviewRead(w, r)
		return strings.ReplaceAll(w.Body.String(), " ", "")
	}
	var newer string
	ctx := &tapAnother{Context: context.Background()}
	ctx.tap = func() { newer = ask(context.Background(), second) }
	got := ask(ctx, first)
	if !strings.Contains(newer, `"ok":true`) {
		t.Errorf("the newer preview was not read: %s", newer)
	}
	if !strings.Contains(got, `"ok":false`) || ctx.asked > 4 {
		t.Errorf("the preview before it was read on (asked %d times): %s", ctx.asked, got)
	}
	if again := ask(context.Background(), first); !strings.Contains(again, `"ok":true`) {
		t.Errorf("the first track cannot be previewed again: %s", again)
	}
}

// ejectWhileReading marks the stick as being ejected once the reader has asked at times whether it is still wanted.
type ejectWhileReading struct {
	context.Context
	asked, at int
	mark      string
}

func (c *ejectWhileReading) Err() error {
	if c.asked++; c.asked == c.at {
		if err := os.WriteFile(c.mark, nil, 0o600); err != nil {
			return err
		}
	}
	return c.Context.Err()
}

// The Eject dialog lies over the track list, so the row stays and goes on waiting: the reader itself has to let go of the file,
// or the stick "could not be ejected".
func TestPreviewReadLetsGoOfAnEjectedStick(t *testing.T) {
	old := prolink.EjectingDir
	prolink.EjectingDir = t.TempDir()
	defer func() { prolink.EjectingDir = old }()
	media := t.TempDir()
	stick := filepath.Join(media, "STICK")
	song := filepath.Join(stick, "Contents", "mix.mp3")
	if err := os.MkdirAll(filepath.Dir(song), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(song, make([]byte, 40<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{MediaRoot: media}}
	ctx := &ejectWhileReading{Context: context.Background(), at: 10, mark: prolink.EjectingMark(stick)}
	ask := func(ctx context.Context) string {
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/preview/read", strings.NewReader(`{"path":"`+song+`"}`)).WithContext(ctx)
		r.RemoteAddr = "127.0.0.1:4000"
		w := httptest.NewRecorder()
		s.handlePreviewRead(w, r)
		return strings.ReplaceAll(w.Body.String(), " ", "")
	}
	if got := ask(ctx); !strings.Contains(got, `"ejecting":true`) || ctx.asked > 12 {
		t.Errorf("the stick was ejected and the reader went on (asked %d times): %s", ctx.asked, got)
	}
	// The Eject failed (another program held the stick): the mark stays until it is mounted again, previews go on.
	if got := ask(context.Background()); !strings.Contains(got, `"ok":true`) || strings.Contains(got, `"ejecting":true`) {
		t.Errorf("no preview after an Eject that failed: %s", got)
	}
}
