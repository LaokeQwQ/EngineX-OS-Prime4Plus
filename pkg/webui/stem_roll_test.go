package webui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const stemRollURL = "http://127.0.0.1:8080/v1/enginex/stem-roll?"

func testRollRequest(q string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, stemRollURL+q, nil)
	r.RemoteAddr = "127.0.0.1:53001"
	return r
}

func testRollFeed(t *testing.T, now *uint64) *stemRollFeed {
	t.Helper()
	f := &stemRollFeed{path: filepath.Join(t.TempDir(), "run", "stem-roll"), clock: func() uint64 { return *now }}
	t.Cleanup(func() {
		if f.f != nil {
			f.f.Close()
		}
	})
	return f
}

func testRollPost(t *testing.T, f *stemRollFeed, q string) {
	t.Helper()
	w := httptest.NewRecorder()
	f.post(w, testRollRequest(q))
	if w.Code != http.StatusOK {
		t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
	}
}

// Decode by the audio reader's offsets, not by sharing a Go encoder.
type rollSlot struct {
	seq, serial, div, start uint32
	posted, id              uint64
}

func readRollSlot(t *testing.T, path string, slot int) rollSlot {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 256 {
		t.Fatalf("stem roll feed: size=%d err=%v", len(data), err)
	}
	b := data[slot*32:]
	le := binary.LittleEndian
	return rollSlot{le.Uint32(b), le.Uint32(b[4:]), le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint64(b[16:]), le.Uint64(b[24:])}
}

func TestStemRollLocalCommandsOnly(t *testing.T) {
	const good = "deck=1&part=0&id=1&op=down&div=4&start=-1"
	now := uint64(1)
	f := testRollFeed(t, &now)
	for _, bad := range []string{
		"deck=0", "deck=5", "part=1", "part=3", "id=0", "id=-1", "id=9007199254740992", "id=1.5", "op=hold",
		"div=0", "div=3", "div=64", "start=-2", "start=4294967295", "start=", "start=1.5",
	} {
		key, _, _ := strings.Cut(bad, "=")
		tokens := strings.Split(good, "&")
		for i, token := range tokens {
			if strings.HasPrefix(token, key+"=") {
				tokens[i] = bad
			}
		}
		if _, ok := parseStemRoll(strings.Join(tokens, "&")); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, q := range []string{good + "&path=file", good + "&part=0", good + "&x=%xx", good + strings.Repeat("&", 256),
		"deck=1&part=0&id=1&op=down&div=1", "deck=1&part=0&id=1&op=up&start=-1",
		"deck=1&part=0&op=keep", "deck=1&id=1&op=up", "deck=1&part=0&id=1&op=keep&div=1"} {
		if _, ok := parseStemRoll(q); ok {
			t.Errorf("accepted %s", q)
		}
	}
	for name, alter := range map[string]func(*http.Request){
		"remote":     func(r *http.Request) { r.RemoteAddr = "192.0.2.1:8888" },
		"wrong host": func(r *http.Request) { r.Host = "control.example:8080" },
		"tunnel":     func(r *http.Request) { r.Header.Set("Cf-Ray", "x") },
		"forwarded":  func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.0.2.1") },
		"origin":     func(r *http.Request) { r.Header.Set("Origin", "https://remote.example") },
		"verb":       func(r *http.Request) { r.Method = http.MethodGet },
		"body":       func(r *http.Request) { r.ContentLength = 1 },
		"query":      func(r *http.Request) { r.URL.RawQuery += "&id=2" },
	} {
		r := testRollRequest(good)
		alter(r)
		w := httptest.NewRecorder()
		f.post(w, r)
		if w.Code != 400 && w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) {
		t.Fatalf("bad control touched feed: %v", err)
	}

	// Route only through the local gateway. Missing fields exercise dispatch
	// without touching the live /run file.
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: t.TempDir(), RekordboxOnDemandSock: "-"}, nil)
	defer s.Close()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, testRollRequest("deck=1"))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid stem roll command") {
		t.Fatalf("deck route: %d %s", w.Code, w.Body.String())
	}
}

func TestStemRollLeaseAndOutOfOrder(t *testing.T) {
	now := uint64(12345678901)
	f := testRollFeed(t, &now)
	post := func(cmd string) { t.Helper(); testRollPost(t, f, "deck=4&part=2&"+cmd) }
	check := func(want rollSlot) {
		t.Helper()
		if got := readRollSlot(t, f.path, 7); got != want {
			t.Fatalf("slot 7: got %+v want %+v", got, want)
		}
	}
	post("id=100&op=up")
	want := rollSlot{seq: 2, posted: now, id: 100}
	check(want)
	now += 200000000
	post("id=100&op=down&div=2&start=1")
	post("id=100&op=keep")
	post("id=100&op=up")
	post("id=101&op=keep")
	check(want)
	post("id=101&op=down&div=8&start=-1")
	want = rollSlot{4, 1, 8, 0xffffffff, now, 101}
	check(want)
	now += 200000000
	post("id=101&op=down&div=16&start=2")
	check(want)
	post("id=101&op=keep")
	want.seq, want.posted = 6, now
	check(want)
	now += 200000000
	post("id=102&op=down&div=32&start=4294967294")
	want = rollSlot{8, 2, 32, 0xfffffffe, now, 102}
	check(want)
	now += 200000000
	post("id=101&op=up")
	post("id=101&op=keep")
	post("id=101&op=down&div=1&start=0")
	check(want)
	post("id=102&op=up")
	want.seq, want.div, want.posted = 10, 0, now
	check(want)
	post("id=102&op=keep")
	post("id=102&op=down&div=2&start=1")
	check(want)

	post("id=103&op=down&div=1&start=0")
	want = rollSlot{12, 3, 1, 0, now, 103}
	now += uint64(900 * time.Millisecond)
	post("id=103&op=keep")
	post("id=103&op=down&div=1&start=0")
	post("id=1&op=down&div=4&start=0")
	check(want) // the audio reader sees the original, expired timestamp
	now += uint64(5 * time.Second)
	post("id=1&op=down&div=4&start=0")
	check(rollSlot{14, 4, 4, 0, now, 1})
	for i := 0; i < 7; i++ {
		if got := readRollSlot(t, f.path, i); got != (rollSlot{}) {
			t.Fatalf("adjacent slot %d: %+v", i, got)
		}
	}
}

func TestStemRollFileAndRestart(t *testing.T) {
	now := uint64(1 << 48)
	f := testRollFeed(t, &now)
	// An incomplete publish with wrapped counters must not be renewed.
	seed := make([]byte, 32)
	binary.LittleEndian.PutUint32(seed, 0xffffffff)
	binary.LittleEndian.PutUint32(seed[4:], 0xffffffff)
	binary.LittleEndian.PutUint32(seed[8:], 4)
	binary.LittleEndian.PutUint64(seed[16:], now-1)
	binary.LittleEndian.PutUint64(seed[24:], 8)
	writeTestFile(t, f.path, seed)
	before, err := os.Stat(f.path)
	if err != nil {
		t.Fatal(err)
	}
	testRollPost(t, f, "deck=1&part=0&id=8&op=keep")
	if got := readRollSlot(t, f.path, 0); got.seq != 0xffffffff || got.posted != now-1 {
		t.Fatalf("renewed torn record: %+v", got)
	}
	testRollPost(t, f, "deck=1&part=0&id=9&op=down&div=2&start=42")
	if got := readRollSlot(t, f.path, 0); got != (rollSlot{2, 1, 2, 42, now, 9}) {
		t.Fatal(got)
	}
	if err := f.f.Close(); err != nil {
		t.Fatal(err)
	}
	f.f = nil
	testRollPost(t, f, "deck=1&part=0&id=8&op=up")
	testRollPost(t, f, "deck=1&part=0&id=9007199254740991&op=down&div=16&start=1")
	if got := readRollSlot(t, f.path, 0); got != (rollSlot{4, 2, 16, 1, now, 9007199254740991}) {
		t.Fatal(got)
	}
	after, err := os.Stat(f.path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("mapped inode changed: %v", err)
	}

	bad := testRollFeed(t, &now)
	raw := bytes.Repeat([]byte{1}, 257)
	writeTestFile(t, bad.path, raw)
	w := httptest.NewRecorder()
	bad.post(w, testRollRequest("deck=1&part=0&id=1&op=up"))
	if got, e := os.ReadFile(bad.path); w.Code != 503 || e != nil || !bytes.Equal(got, raw) {
		t.Fatalf("oversized file modified: %d %v", w.Code, e)
	}
}

func TestStemRollConcurrentVoices(t *testing.T) {
	now := uint64(100)
	f := testRollFeed(t, &now)
	var wg sync.WaitGroup
	for slot := range 8 {
		for id := 1; id <= 8; id++ {
			wg.Go(func() {
				cmd := fmt.Sprintf("deck=%d&part=%d&id=%d&op=", slot/2+1, 2*(slot%2), id)
				testRollPost(t, f, cmd+fmt.Sprintf("down&div=4&start=%d", slot))
				if id < 8 {
					testRollPost(t, f, cmd+"up")
				}
			})
		}
	}
	wg.Wait()
	for i := range 8 {
		got := readRollSlot(t, f.path, i)
		if got.id != 8 || got.serial == 0 || got.seq == 0 || got.seq&1 != 0 || got.div != 4 || got.start != uint32(i) || got.posted != now {
			t.Fatalf("voice %d: %+v", i, got)
		}
	}
}

// An up for the next press may reach HTTP before its down. It must also
// stop the old roll, without letting either heartbeat renew it.
func TestStemRollEarlyReleaseAndClock(t *testing.T) {
	now := uint64(3 * time.Second)
	f := testRollFeed(t, &now)
	push := func(cmd string) { t.Helper(); testRollPost(t, f, "deck=1&part=0&"+cmd) }
	check := func(want rollSlot) {
		t.Helper()
		if got := readRollSlot(t, f.path, 0); got != want {
			t.Fatalf("slot 0: got %+v want %+v", got, want)
		}
	}

	push("id=2&op=down&div=4&start=100")
	want := rollSlot{2, 1, 4, 100, now, 2}
	now = 0
	w := httptest.NewRecorder()
	f.post(w, testRollRequest("deck=1&part=0&id=2&op=keep"))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("no monotonic clock: %d", w.Code)
	}
	check(want)
	now = want.posted - 1
	push("id=2&op=keep")
	check(want)
	now = want.posted + uint64(900*time.Millisecond) - 1
	push("id=2&op=keep")
	want.seq, want.posted = 4, now
	check(want)
	now++
	push("id=3&op=up")
	want.seq, want.posted, want.id, want.div = 6, now, 3, 0
	now++
	push("id=2&op=keep")
	push("id=3&op=down&div=8&start=-1")
	push("id=3&op=keep")
	check(want)
}

func TestPerformancePadWireFormat(t *testing.T) {
	// Every accepted high word must reach the reader unchanged. Also try
	// valid parts with the other part's code and the unused option bits.
	check := func(part, word int, start string, want bool) {
		t.Helper()
		q := fmt.Sprintf("deck=4&part=%d&id=100&op=down&div=%d&start=%s", part, word, start)
		c, ok := parseStemRoll(q)
		if ok != want || ok && (c.div != uint32(word) || c.slot != 6+part/2 || (start == "-1") != (c.start == ^uint32(0))) {
			t.Fatalf("%s -> %+v, ok=%v, want %v", q, c, ok, want)
		}
	}
	for option := 0; option < 16; option++ {
		for _, n := range []int{1, 2, 3, 4, 8, 12, 16, 32, 33} {
			b := 0x1000 + option*256 + n
			check(2, b, "777", option&7 <= 2 && (n == 4 || n == 8 || n == 16 || n == 32))
			check(0, b, "777", false)
			w := 0x2000 + option*256 + n
			check(0, w, "-1", option&7 <= 4 && (n == 1 || n == 2 || n == 4 || n == 8 || n == 12 || n == 16))
			check(2, w, "-1", false)
		}
		for n := 0; n <= 25; n++ {
			key := 0x3000 + option*256 + n
			check(0, key, "-1", option <= 2 && n <= 24)
			check(2, key, "-1", false)
			check(0, key, "777", false)
		}
	}
	for _, bad := range []int{0x104, 0x1000, 0x4004, 0x10004, 0x12004} {
		check(0, bad, "-1", false)
	}
	now := uint64(700000)
	f := testRollFeed(t, &now)
	for i, c := range []struct{ part, word int }{{2, 0x1a20}, {0, 0x2c0c}, {0, 0x3218}} {
		raw := fmt.Sprintf("deck=4&part=%d&id=%d&op=down&div=%d&start=-1", c.part, i+1, c.word)
		r := httptest.NewRecorder()
		f.post(r, testRollRequest(raw))
		if r.Code != http.StatusOK {
			t.Fatalf("%s -> %d", raw, r.Code)
		}
		slot := readRollSlot(t, f.path, 6+c.part/2)
		if slot.div != uint32(c.word) || slot.start != ^uint32(0) || slot.id != uint64(i+1) {
			t.Fatalf("%s: %+v", raw, slot)
		}
	}
}

func TestStemRollReportsInactiveLease(t *testing.T) {
	now := uint64(12345678901)
	f := testRollFeed(t, &now)
	check := func(cmd string, accepted bool) {
		t.Helper()
		w := httptest.NewRecorder()
		f.post(w, testRollRequest("deck=1&part=0&"+cmd))
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"ok":%t}`, accepted) {
			t.Fatalf("%s: %d %q, want accepted=%v", cmd, w.Code, w.Body.String(), accepted)
		}
	}
	check("id=22&op=up", true)
	check("id=22&op=down&div=8&start=-1", false)
	check("id=23&op=down&div=12304&start=-1", true)
	check("id=22&op=keep", false)
	check("id=23&op=keep", true)
	now += stemRollLease
	check("id=23&op=keep", false)
	check("id=23&op=up", true)
}
