package mods

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// MODS_FIT=<interface folder>:<folder with Mod packages>:<new folder> writes the screens of every Mod there as this version shows them, one
// folder "<id> <version>" for each. tools/az01-packer/test_mods_hide_screens.py asks for it and looks for lines of ours that are missing.
func TestFitTheScreensOfThePackages(t *testing.T) {
	arg := filepath.SplitList(os.Getenv("MODS_FIT"))
	if len(arg) != 3 {
		t.Skip("MODS_FIT is not set")
	}
	set := pages{ui: arg[0]}
	if err := set.load(); err != nil || len(set.old) == 0 {
		t.Fatal("the interface folder does not know the screens of older versions: ", err)
	}
	packages, _ := filepath.Glob(filepath.Join(arg[1], "*.tar.gz"))
	for _, file := range packages {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(file, err)
		}
		files := map[string]string{}
		for in := tar.NewReader(gz); ; {
			h, err := in.Next()
			if errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(file, err)
			}
			if h.Typeflag == tar.TypeReg && (strings.HasSuffix(h.Name, ".qml") || path.Base(h.Name) == "mod.json") {
				data, err := io.ReadAll(in)
				if err != nil {
					t.Fatal(file, err)
				}
				files[strings.TrimPrefix(h.Name, "./")] = string(data)
			}
		}
		top := ""
		for name := range files {
			if path.Base(name) == "mod.json" && (top == "" || len(name) < len(top)) {
				top = name
			}
		}
		var mod Mod
		if err := json.Unmarshal([]byte(files[top]), &mod); err != nil {
			t.Fatal(file, err)
		}
		for src, dst := range mod.QMLFiles {
			if ownPage(dst) {
				continue
			}
			var c Carried
			text, _ := set.carry(mod, dst, files[path.Join(path.Dir(top), src)], "", &c)
			if len(c.AsIs) > 0 {
				t.Errorf("%s %s: %s cannot be fitted", mod.ID, mod.Version, dst)
			}
			out := filepath.Join(arg[2], mod.ID+" "+mod.Version, filepath.FromSlash(dst))
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
