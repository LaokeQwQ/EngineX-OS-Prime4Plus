package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityAuditCredentialReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "record.json")
	type record struct{ Generation int }
	if err := SaveJSON(path, record{1}); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err = SaveJSON(path, record{2}); err != nil {
		t.Fatal(err)
	}
	newFile, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer newFile.Close()
	for _, e := range []struct {
		f    *os.File
		want int
	}{{old, 1}, {newFile, 2}} {
		info, err := e.f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("published mode=%v", info.Mode().Perm())
		}
		var got record
		if err = json.NewDecoder(e.f).Decode(&got); err != nil || got.Generation != e.want {
			t.Fatalf("reader generation=%d want=%d, err=%v", got.Generation, e.want, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("unexpected publication debris (read error %v)", err)
	}
}

type auditHTTPFunc func(*http.Request) (*http.Response, error)

func (f auditHTTPFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// This synthetic transport is a fixture, not a live provider. On an upstream
// failure neither its diagnostic body nor sensitive request metadata should
// become part of the user-facing error.
func TestSecurityAuditProviderErrorRedaction(t *testing.T) {
	const label = "private-test-record"
	client := &http.Client{Transport: auditHTTPFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{Request: r, StatusCode: 403, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(label))}, nil
	})}
	err := JSON(t.Context(), client, http.MethodGet, "https://catalog.invalid/?label="+label, nil, nil, &struct{}{})
	if !errors.Is(err, StatusError(403)) || strings.Contains(err.Error(), label) {
		t.Fatal("unexpected provider error disclosure or status")
	}
}
