package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommunityModDownload(t *testing.T) {
	base := t.TempDir()
	const id = "xdj-az-ui-theme"
	const filename = id + "-3.1.3.tar.gz"
	archive, err := os.ReadFile("../../docs/mods/packages/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	upstream := "https://enginexdj.com/mods/packages/" + filename
	var requests int
	body := archive
	redirect := ""
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("console credentials sent to the download host")
		}
		if r.URL.String() != upstream && r.URL.String() != "https://release-assets.githubusercontent.com/package" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		res := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}
		if redirect != "" && r.URL.String() == upstream {
			res.StatusCode = 302
			res.Header.Set("Location", redirect)
		}
		return res, nil
	})}
	srv := New(Config{AccessToken: "test-code", StateDir: filepath.Join(base, "state"), UIDir: filepath.Join(base, "ui"), HTTP: client}, nil)
	defer srv.Close()
	get := func(path string, auth bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/mods"+path, nil)
		if auth {
			r.Header.Set("Authorization", "Bearer test-code")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status %d, want %d", path, w.Code, want)
		}
		return w
	}
	var v modsListResponse
	if err := json.Unmarshal(get("", true, 200).Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range v.Community {
		if m.ID == id {
			found = m.Compatibility == "EngineX OS 5.4.0.4+" && strings.Contains(m.Models, "PRIME 4 G2")
		}
	}
	if !found {
		t.Fatal("missing author compatibility information")
	}
	const path = "/download/" + id
	get(path, false, 401)
	get("/download/not-listed", true, 404)
	get("/download/tailscale-remote", true, 404)
	if requests != 0 {
		t.Fatal("unexpected download")
	}
	// #457 v3 was submitted as an attachment. No tagged release is needed.
	hosted := get(path, true, 200)
	if requests != 1 || !bytes.Equal(hosted.Body.Bytes(), archive) {
		t.Fatal("expected exact catalog archive from Pages")
	}
	// Keep coverage of the separate GitHub release redirect path.
	prev := communityCatalog
	defer func() { communityCatalog = prev }()
	communityCatalog = append([]communityMod(nil), currentCommunityCatalog()...)
	for i := range communityCatalog {
		if communityCatalog[i].ID == id {
			communityCatalog[i].SourceURL = "https://github.com/example/theme/releases/tag/v3.1.3"
		}
	}
	upstream = "https://github.com/example/theme/releases/download/v3.1.3/" + filename
	requests = 0
	redirect = "https://release-assets.githubusercontent.com/package"
	w := get(path+"?url=https://invalid.example/", true, 200)
	if requests != 2 || !bytes.Equal(w.Body.Bytes(), archive) || !strings.Contains(w.Header().Get("Content-Disposition"), filename) {
		t.Fatal("expected an intact download through the release redirect")
	}
	redirect = "https://invalid.example/"
	get(path, true, 502)
	redirect = ""
	for _, bad := range [][]byte{archive[:len(archive)-1], append(bytes.Clone(archive), 0), make([]byte, len(archive))} {
		body = bad
		if w := get(path, true, 502); w.Header().Get("Content-Disposition") != "" {
			t.Fatal("returned a corrupt archive as a download")
		}
	}
	if _, err := os.Stat(filepath.Join(base, "mods", id)); !os.IsNotExist(err) {
		t.Fatal("download installed a mod")
	}
}
