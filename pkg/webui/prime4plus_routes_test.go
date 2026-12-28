package webui

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/pinyin"
)

func TestPrime4PlusRoutesAndShutdown(t *testing.T) {
	s := New(Config{AccessToken: "ABCD-1234", UIDir: t.TempDir(), StateDir: t.TempDir(), StageLinQAddr: "127.0.0.1:0"}, nil)
	t.Cleanup(func() {
		s.Close()
		if _, ok := tunnelRoutesRegistered.Load(s); ok {
			t.Error("closed server retained by tunnel route registry")
		}
		s.stageLinq.mu.Lock()
		defer s.stageLinq.mu.Unlock()
		if s.stageLinq.listening || s.stageLinq.conn != nil {
			t.Error("StageLinQ listener still active after close")
		}
	})
	if s.stageLinq.Addr() == "" {
		t.Fatal("StageLinQ loopback listener did not start")
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:42220"
		if path == "/skin-editor" {
			req.Header.Set("Authorization", "Bearer "+s.AccessToken())
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, w.Code)
		}
		return w
	}
	editor, err := assets.ReadFile("skin_editor.html")
	if err != nil || len(editor) == 0 || !bytes.Equal(get("/skin-editor").Body.Bytes(), editor) {
		t.Fatalf("skin editor is not served from the embedded file: %v", err)
	}
	for _, id := range builtinPresetArtIDs {
		w := get("/v1/enginex/theme/preset-art/" + id)
		cfg, err := jpeg.DecodeConfig(w.Body)
		if err != nil || cfg.Width != 1280 || cfg.Height != 800 {
			t.Errorf("%s: expected a 1280x800 JPEG, got %dx%d (%v)", id, cfg.Width, cfg.Height, err)
		}
	}
	var status NetworkStatus
	if err := json.NewDecoder(get("/v1/enginex/network/status").Body).Decode(&status); err != nil || !status.StageLinQ.Listening {
		t.Errorf("network status does not report StageLinQ listener: %v", err)
	}
	if s.imeEngine != nil {
		t.Fatal("IME was allocated before the first query")
	}
	var result pinyin.QueryResult
	if err := json.NewDecoder(get("/v1/enginex/ime/candidates?q=nihao").Body).Decode(&result); err != nil || len(result.Candidates) == 0 || result.Candidates[0].Text != "你好" {
		t.Errorf("IME nihao: %+v (%v)", result, err)
	}
}

func TestUSBAudioHelperPathByBoard(t *testing.T) {
	const bundle = "/data/enginex/bundle/bin/enginex-usb-audio"
	board := imagePrefix([]string{"inmusic,jc11s"})
	if got := usbAudioHelperPath(board); got != bundle {
		t.Fatalf("JC11S helper: %q, want %q", got, bundle)
	}
	for _, other := range []string{"", "PRIME4", "SCLIVE4", "PRIMEGOPLUS"} {
		if got := usbAudioHelperPath(other); got != "" {
			t.Errorf("unexpected bundle override for %q: %q", other, got)
		}
	}
}
