package webui

import (
	"bytes"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func TestRekordboxWaveRoute(t *testing.T) {
	stick, ask := fileServer(t, 1, convert(t))
	status, body := ask(RekordboxWaveRoute, rbFileRequest{File: filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))})
	if status != http.StatusOK || !bytes.HasPrefix(body, []byte("RBXW1")) || len(body) != 57+12 {
		t.Fatalf("status %d, %d bytes: %.60q", status, len(body), body)
	}
	if status, _ = ask(RekordboxWaveRoute, rbFileRequest{File: "/etc/passwd"}); status != http.StatusNotFound {
		t.Fatalf("a file outside the drives: status %d", status)
	}
}
