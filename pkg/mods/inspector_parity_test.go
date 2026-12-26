package mods

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The browser runs the same declarative corpus: .json members contain the
// merged manifest, trailing slashes are directories, other files are inert QML.
func TestInspectorArchiveParity(t *testing.T) {
	var corpus struct {
		Manifest map[string]json.RawMessage
		Members  []string
		Cases    []struct {
			Case    string
			Accept  bool
			Members []string
			Fields  map[string]json.RawMessage
			Omit    []string
			Page    string // what the QML members hold instead of an empty Item
		}
	}
	data, err := os.ReadFile("../../docs/mods/testdata/inspector-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("empty shared corpus")
	}
	for _, tc := range corpus.Cases {
		t.Run(tc.Case, func(t *testing.T) {
			manifest := make(map[string]json.RawMessage)
			for k, v := range corpus.Manifest {
				manifest[k] = v
			}
			for k, v := range tc.Fields {
				manifest[k] = v
			}
			for _, k := range tc.Omit {
				delete(manifest, k)
			}
			encoded, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			members := tc.Members
			if members == nil {
				members = corpus.Members
			}
			var archive bytes.Buffer
			gz := gzip.NewWriter(&archive)
			tw := tar.NewWriter(gz)
			for _, name := range members {
				contents := []byte(cmp.Or(tc.Page, "Item {}\n"))
				h := tar.Header{Name: name, Mode: 0644, Typeflag: tar.TypeReg}
				if strings.HasSuffix(name, "/") {
					h.Typeflag = tar.TypeDir
					h.Mode = 0755
					contents = nil
				} else if strings.HasSuffix(name, ".json") {
					contents = encoded
				}
				h.Size = int64(len(contents))
				if err := tw.WriteHeader(&h); err != nil {
					t.Fatal(err)
				}
				if len(contents) > 0 {
					if _, err := tw.Write(contents); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			tmp := t.TempDir()
			m := NewManager(filepath.Join(tmp, "media"), filepath.Join(tmp, "ui"))
			m.host = func() modHost { return modHost{version: "5.4.0.10", board: "jc11"} }
			mod, err := m.InstallArchive(&archive)
			if (err == nil) != tc.Accept {
				t.Fatalf("want acceptance %t, mod=%+v err=%v", tc.Accept, mod, err)
			}
			if tc.Accept && (mod == nil || !mod.Valid || mod.Enabled) {
				t.Fatalf("want valid, disabled install; got %+v", mod)
			}
			if !tc.Accept {
				if _, err := os.Stat(filepath.Join(tmp, "mods", "inspector-test")); !os.IsNotExist(err) {
					t.Fatalf("unexpected published mod: %v", err)
				}
			}
		})
	}
}
