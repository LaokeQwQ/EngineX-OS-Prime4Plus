package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrimeGUIBootstrapAndMark(t *testing.T) {
	dir := t.TempDir()
	usePrimeGUI(t, dir)
	a := testGUIApp()
	a.base.WorkDir = dir
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-EngineX-Token", a.session)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, w.Code)
		}
		return w
	}

	var b struct {
		Version    string
		Prime4Plus bool
		Models     []guiModel
	}
	if err := json.Unmarshal(get("/api/bootstrap").Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if !b.Prime4Plus || b.Version != primeInstallerTag || len(b.Models) != 1 || b.Models[0].Code != "jc11s" {
		t.Fatalf("wrong installer bootstrap: %+v", b)
	}
	if strings.Count(get("/").Body.String(), "/static/mark.png") != 2 {
		t.Fatal("use the white mark in the header and favicon")
	}
	img := get("/static/mark.png")
	if img.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(img.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("original PNG logo not served")
	}
}

func TestPrimeGUIInvalidSelectionCannotStart(t *testing.T) {
	usePrimeGUI(t, t.TempDir())
	for _, body := range []string{
		"{\"action\":\"install\",\"localOnly\":true,\"bundlePath\":\"   \"}",
		"{\"action\":\"restore_stock\",\"bundlePath\":\"some.img\"}",
		"{\"action\":\"uninstall\",\"localOnly\":true,\"bundlePath\":\"some.img\"}",
	} {
		a := testGUIApp()
		a.run = func(context.Context, *options) error { return nil }
		r := httptest.NewRequest(http.MethodPost, "/api/job/start", strings.NewReader(body))
		r.Header.Set("X-EngineX-Token", a.session)
		r.Header.Set("X-EngineX-CSRF", a.csrf)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != http.StatusBadRequest || a.snapshot().State != "idle" {
			t.Fatalf("invalid selection %q was not rejected before start: status %d", body, w.Code)
		}
	}
}

func TestGUIFreshJobOptions(t *testing.T) {
	base := &options{Repo: defaultGitHubRepo, Mirror: "off", Subnets: []string{}, GeoIPURLs: []string{"first"},
		Yes: true, release: "previous", hinted: map[string]bool{"previous": true}, Password: "not shared", Key: "old path"}
	other := base.guiOptions()
	if other.Repo != base.Repo || other.Mirror != base.Mirror || other.Subnets == nil || len(other.GeoIPURLs) != 1 {
		t.Fatal("lost GUI job settings")
	}
	other.GeoIPURLs[0] = "second"
	if other.Yes || other.Password != "" || other.Key != "" || other.release != "" || other.hinted != nil || base.GeoIPURLs[0] != "first" {
		t.Fatal("job state must not be copied between operations")
	}
}

func TestPrimeInstallerRefusesOtherOrMultipleDecks(t *testing.T) {
	usePrimeGUI(t, t.TempDir())
	prime := deck{Known: true, Board: "jc11s"}
	if err := checkInstallerDecks([]deck{prime, {Name: "other StageLinQ device"}}); err != nil {
		t.Fatal(err)
	}
	if err := checkInstallerModel(gen2Boards["jc11s"]); err != nil {
		t.Fatal(err)
	}
	for _, ds := range [][]deck{
		{prime, prime},
		{{Known: true, Board: "jc11"}},
		{{Known: true, UIBoard: "jp24"}},
		{{Known: true, Board: "jc11s", UIBoard: "jp21"}},
	} {
		if checkInstallerDecks(ds) == nil {
			t.Fatalf("ambiguous or incompatible LAN selection: %+v", ds)
		}
	}
	if checkInstallerModel(gen1Boards["jc11"]) == nil || checkInstallerModel(gen2Boards["jp24"]) == nil {
		t.Fatal("wrong USB model accepted")
	}
	primeInstallerTag = ""
	if checkInstallerModel(gen2Boards["jp24"]) != nil || checkInstallerDecks([]deck{prime, prime}) != nil {
		t.Fatal("universal installer unexpectedly restricted")
	}
}

func TestPrimeInstallerOwnVersionRequiresMatchingRevision(t *testing.T) {
	dir := t.TempDir()
	usePrimeGUI(t, dir)
	old := installerVersion
	t.Cleanup(func() { installerVersion = old })
	installerVersion = "5.4.0.6"
	name := "PRIME4PLUS-" + installerVersion + bundleSuffix
	data := []byte("offline package fixture")
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSidecars(t, dir, map[string]string{name: hexSHA(data)}, testReleasePriv, "v5.4.0.6-r3")
	o := &options{Out: io.Discard}
	if path, err := ownVersionPackage(o, "PRIME4PLUS"); err == nil || !strings.Contains(err.Error(), "revisions differ") || path != "" {
		t.Fatalf("silent revision mismatch: path %q err %v", path, err)
	}
	primeInstallerTag = "v5.4.0.6-r3"
	if path, err := ownVersionPackage(o, "PRIME4PLUS"); err != nil || path != file {
		t.Fatalf("matching revision: path %q err %v", path, err)
	}
}
