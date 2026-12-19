package mods

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityAuditModTreeBoundsAndDigestCompatibility(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "a"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a/b", "a-z"} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := sha256.New()
	for _, rel := range []string{".", "a", "a/b", "a-z"} {
		st, err := os.Lstat(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%q %v\n", rel, st.Mode().Type())
		if st.Mode().IsRegular() {
			fmt.Fprint(h, "x1\n")
		}
	}
	got, err := modDigestBounded(root, 4, 2)
	if err != nil || got != fmt.Sprintf("%x", h.Sum(nil)) {
		t.Fatalf("legacy DFS digest: %s, %v", got, err)
	}
	if _, err := modDigestBounded(root, 3, 2); err == nil {
		t.Fatal("total budget was not shared by subdirectories")
	}
	if _, err := modDigestBounded(root, 4, 1); err == nil {
		t.Fatal("depth bound exceeded")
	}
	if _, err := boundedDir(root, 1); err == nil {
		t.Fatal("oversized discovery root accepted")
	}
}

func TestSecurityAuditModCacheBoundAndRemoval(t *testing.T) {
	base := t.TempDir()
	m := NewManager("", filepath.Join(base, "ui"))
	mod, err := m.InstallArchive(bytes.NewReader(testArchive(t, map[string]string{"manifest.json": `{"id":"cache-example","script":"run.sh"}`, "run.sh": "exit 0"}, "")))
	if err != nil {
		t.Fatal(err)
	}
	digestCacheMu.Lock()
	saved := digestCache
	digestCache = map[string]digestEntry{}
	for i := 0; i < maxModDigestCache; i++ {
		digestCache[fmt.Sprint(i)] = digestEntry{}
	}
	digestCacheMu.Unlock()
	t.Cleanup(func() { digestCacheMu.Lock(); digestCache = saved; digestCacheMu.Unlock() })
	if _, err := modDigest(mod.Dir); err != nil {
		t.Fatal(err)
	}
	digestCacheMu.Lock()
	n := len(digestCache)
	_, ok := digestCache[mod.Dir]
	digestCacheMu.Unlock()
	if n != maxModDigestCache || !ok {
		t.Fatal("cache bound/insert")
	}
	if err := m.UninstallMod(mod.ID); err != nil {
		t.Fatal(err)
	}
	digestCacheMu.Lock()
	_, ok = digestCache[mod.Dir]
	digestCacheMu.Unlock()
	if ok {
		t.Fatal("removed mod remained cached")
	}
}

func TestSecurityAuditManifestInstallMatchesDiscoveryBound(t *testing.T) {
	const doc = `{"id":"size-example","script":"run.sh"}`
	for _, n := range []int{maxManifestBytes, maxManifestBytes + 1} {
		base := t.TempDir()
		m := NewManager("", filepath.Join(base, "ui"))
		_, err := m.InstallArchive(bytes.NewReader(testArchive(t, map[string]string{"manifest.json": doc + strings.Repeat(" ", n-len(doc)), "run.sh": "exit 0"}, "")))
		if (err == nil) != (n == maxManifestBytes) {
			t.Fatalf("size %d: %v", n, err)
		}
		_, stat := os.Stat(filepath.Join(base, "mods", "size-example"))
		if n > maxManifestBytes && !os.IsNotExist(stat) {
			t.Fatal("unreadable manifest published")
		}
	}
}
