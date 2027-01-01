package webui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Follow the same router, query, sequence and save path as scCall on a deck.
func TestPerformancePadEditKeepsBothBanks(t *testing.T) {
	mockCompatible(t, "inmusic,jc11s")
	cfg := Config{UIDir: t.TempDir(), StateDir: t.TempDir()}
	s := New(cfg, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	want := slices.Clone(uiCustomPadDefaults)
	want[11] = "STEM_RELAY_MASHUP"
	if code, _ := uiPost(t, srv.URL, "customPads="+url.QueryEscape(strings.Join(want, ","))); code != http.StatusOK {
		t.Fatalf("seed: %d", code)
	}
	if code, _ := uiPost(t, srv.URL, "customPad12=NONE"); code != http.StatusBadRequest {
		t.Fatalf("hidden right bank accepted: %d", code)
	}
	want[0] = "LAST_WORD_1/4"
	code, hdr, got := uiPostSeq(t, srv.URL, "customPad1=LAST_WORD_1%2F4", "qml-pad", 2)
	if code != http.StatusOK || hdr.Get("X-UI-Rev") == "" || !slices.Equal(got.CustomPads, want) || !slices.Equal(got.PadModeSlots, uiPadModeSlotDefaults) {
		t.Fatalf("pad 1: %d pads=%v modes=%v", code, got.CustomPads, got.PadModeSlots)
	}
	if code, _, _ := uiPostSeq(t, srv.URL, "customPad1=NONE", "qml-pad", 1); code != http.StatusConflict {
		t.Fatalf("stale write: %d", code)
	}
	if code, _ := uiPost(t, srv.URL, "customPadsSplit=1"); code != http.StatusOK {
		t.Fatalf("split: %d", code)
	}
	want[15] = "AUTO_BUILD_UP_16"
	code, got = uiPost(t, srv.URL, "padModeSlot4=CUSTOM&customPad16=AUTO_BUILD_UP_16")
	if code != http.StatusOK || !got.CustomPadsSplit || !slices.Equal(got.CustomPads, want) ||
		!slices.Equal(got.PadModeSlots, []string{"Default", "Default", "Default", "CUSTOM"}) {
		t.Fatalf("pad 16 and mode: %d pads=%v modes=%v", code, got.CustomPads, got.PadModeSlots)
	}
	fresh := New(cfg, nil)
	defer fresh.Close()
	if v := fresh.loadUI(); !slices.Equal(v.CustomPads, want) || !v.CustomPadsSplit || !slices.Equal(v.PadModeSlots, got.PadModeSlots) {
		t.Fatalf("after reload: pads=%v modes=%v", v.CustomPads, v.PadModeSlots)
	}
}

func TestPerformancePadEditScopeAndValidation(t *testing.T) {
	mockCompatible(t, "inmusic,jc11s")
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "code"}, nil)
	defer s.Close()
	post := func(path, query, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path+"?"+query, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4321"
		r.Header.Set("Authorization", "Bearer code")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s?%s: HTTP %d want %d", path, query, w.Code, want)
		}
	}
	conf := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const deck = "/v1/enginex/ui"
	// The full editor is still available on the browser API.
	all := "customPads=" + url.QueryEscape(strings.Join(uiCustomPadDefaults, ","))
	post("/api/ui", all+"&customPadsSplit=1", "", http.StatusOK)
	before := conf()
	for _, q := range []string{
		"customPad=NONE", "customPad0=NONE", "customPad17=NONE", "customPad01=NONE",
		"customPad%2B1=NONE", "customPad1%20=NONE", "customPad%EF%BC%91=NONE",
		"customPad1=", "customPad1=none", "customPad1=+NONE", "customPad1=NONE%00",
		"customPad1=LAST_WORD_1%2F8", "customPad1=NONE&customPad1=NONE", "customPad1=NONE&customPad2=NONE",
		"customPad1=NONE&" + all, "customPad1=NONE&customPadsSplit=0",
		"customPad1=NONE&padModeSlot1=CUES", "customPad1=NONE&padModeSlot1=CUSTOM&padModeSlot1=CUSTOM",
		"customPad1=NONE&padModeSlot5=CUSTOM", "customPad1=NONE&applyScene=1",
		"customPad1=NONE&customPad2=%ZZ", "customPad1=%ZZ&padModeSlot1=CUSTOM",
	} {
		post(deck, q, "", http.StatusBadRequest)
		if conf() != before {
			t.Fatalf("%q changed the saved mapping", q)
		}
	}
	post(deck, "customPad2=NONE", "{\"customPad2\":\"CUE3\"}", http.StatusBadRequest)
	post("/api/ui", "customPad2=NONE", "", http.StatusForbidden)
	post("/api/ui", "", "{\"customPad2\":\"NONE\"}", http.StatusForbidden)
	if conf() != before {
		t.Fatal("ambiguous or remote edit reached disk")
	}
}

func TestPerformancePadEditOnlyOnPrime4Plus(t *testing.T) {
	mockCompatible(t, "inmusic,jc11")
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "customPad2=NONE"); code != http.StatusForbidden {
		t.Fatalf("PRIME 4 accepted a PRIME 4+ editor request: %d", code)
	}
}

func TestPerformancePadEditsMergeAtSave(t *testing.T) {
	mockCompatible(t, "inmusic,jc11s")
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	request := func(path string) int {
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?"+path, nil)
		r.RemoteAddr = "127.0.0.1:4321"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	want := slices.Clone(uiCustomPadDefaults)
	done := make(chan int, 8)
	for n := 1; n <= 8; n++ {
		job := "CUE" + strconv.Itoa(9-n)
		want[n-1] = job
		go func() { done <- request("customPad" + strconv.Itoa(n) + "=" + job) }()
	}
	for range 8 {
		if code := <-done; code != http.StatusOK {
			t.Errorf("concurrent edit: HTTP %d", code)
		}
	}
	if v := s.loadUI(); !slices.Equal(v.CustomPads, want) {
		t.Fatalf("lost pad edits: %v", v.CustomPads)
	}
}
