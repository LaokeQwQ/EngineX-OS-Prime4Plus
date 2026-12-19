package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAudioPreviewStaticAssets(t *testing.T) {
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), AccessToken: "preview-test"}, nil)
	defer s.Close()
	for _, path := range []string{"", "worker.js", "preview.js", "preview.wasm"} {
		req := httptest.NewRequest(http.MethodGet, "/api/audio-preview/"+path, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code == 200 {
			t.Fatalf("anonymous access to %s", path)
		}
		req.Header.Set("Authorization", "Bearer preview-test")
		w = httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Fatalf("asset %s: %d", path, w.Code)
		}
		if path == "preview.wasm" && !strings.HasPrefix(w.Body.String(), "\x00asm") {
			t.Fatal("not WebAssembly")
		}
	}
}
