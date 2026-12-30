package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfflineBundleRevisionTie(t *testing.T) {
	oldVersion := installerVersion
	t.Cleanup(func() { installerVersion = oldVersion })
	installerVersion = "dev" // exercise the offline cache fallback, not the matching installer sibling
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	o := &options{Repo: "Cd1s/EngineX-OS", Out: io.Discard}
	useRelease(o, srv)
	dir := t.TempDir()
	when := time.Unix(1700000000, 0)
	const prefix = "PRIME4PLUS"
	name := func(rev string) string {
		return prefix + "-5.4.0.6-EngineX-OS-Denon-PRIME-4-PLUS-JC11S" + rev + "-Update.img"
	}
	for _, rev := range []string{"-r10", "", "-r02", "-r09"} {
		p := filepath.Join(dir, name(rev))
		if err := os.WriteFile(p, []byte("synthetic image "+rev), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	// Equal timestamps (e.g. unpacked download) used to leave the alphabetically
	// earliest image first. The error must name the latest revision, never flash it.
	if got, err := fetchBundle(t.Context(), o, prefix, dir); got != "" || err == nil || !strings.Contains(err.Error(), name("-r10")) || !strings.Contains(err.Error(), "nothing flashed") {
		t.Errorf("equal timestamps, no signed list: got path %q, error %v; want r10 refused", got, err)
	}
	// A genuinely newer mtime still goes first (only ties change).
	p02 := filepath.Join(dir, name("-r02"))
	newer := when.Add(time.Second)
	if err := os.Chtimes(p02, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got, err := fetchBundle(t.Context(), o, prefix, dir); got != "" || err == nil || !strings.Contains(err.Error(), name("-r02")) || !strings.Contains(err.Error(), "nothing flashed") {
		t.Errorf("distinct timestamps, no signed list: got path %q, error %v; want r02 refused", got, err)
	}
	if err := os.Chtimes(p02, when, when); err != nil {
		t.Fatal(err)
	}
	// A valid signed manifest is authoritative regardless of candidate ordering.
	writeSidecars(t, dir, map[string]string{name("-r09"): hexSHA([]byte("synthetic image -r09"))}, testReleasePriv, "v5.4.0.6-r9")
	if got, err := fetchBundle(t.Context(), o, prefix, dir); err != nil || got != filepath.Join(dir, name("-r09")) || o.release != "v5.4.0.6-r9" {
		t.Errorf("equal timestamps, signed r09: got path %q, release %q, error %v", got, o.release, err)
	}
}

func TestPrime4PlusLocalPackageOrder(t *testing.T) {
	oldVersion, oldExecutable := installerVersion, installerExecutable
	t.Cleanup(func() { installerVersion, installerExecutable = oldVersion, oldExecutable })
	installerVersion = "5.4.0.6"
	dir := filepath.Join(t.TempDir(), "Engine [P4+] downloads")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installerExecutable = func() (string, error) { return filepath.Join(dir, "enginex-installer"), nil }
	const prefix = "PRIME4PLUS"
	const base = prefix + "-5.4.0.6-EngineX-OS-Denon-PRIME-4-Plus-JC11S"
	const first = base + "-Update.img"
	const next = base + "-r01-Update.img"
	const bundle = prefix + "-5.4.0.6" + bundleSuffix
	when := time.Unix(1700000000, 0)
	for _, name := range []string{first, next, bundle, "SC5000-5.4.0.6" + bundleSuffix} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, base+"-r99-Update.img"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		listed []string
		want   string
	}{
		{nil, next}, // Same timestamp: an explicit r01 ranks above the original.
		{[]string{bundle}, bundle},
		{[]string{first, bundle}, first},
		{[]string{next, bundle}, next},
	} {
		if c.listed != nil {
			files := map[string]string{}
			for _, name := range c.listed {
				files[name] = hexSHA([]byte(name))
			}
			if err := os.WriteFile(filepath.Join(dir, sumsFile), sumsOf(files), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := localBundle(dir, prefix); got != filepath.Join(dir, c.want) {
			t.Errorf("offline, list %v: got %q, want %q", c.listed, got, c.want)
		}
		// The list alone orders candidates but cannot authorize installation.
		if got, err := ownVersionPackage(&options{Out: io.Discard}, prefix); got != "" || err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "no verified signed list") {
			t.Errorf("sibling, list %v: got %q, %v; want %s refused", c.listed, got, err, c.want)
		}
	}
	if got, err := ownVersionPackage(&options{Out: io.Discard}, "SC5000"); got != "" || err != nil {
		t.Fatalf("Gen-1 must ignore bundles: got %q, %v", got, err)
	}
}
