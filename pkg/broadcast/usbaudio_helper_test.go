package broadcast

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUSBAudioChecksInstalledHelperOnEachApply(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(helper, link); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultUSBAudioConfig()
	mgr := NewUSBAudioManager("", helper, "")
	if err := mgr.Apply(cfg); err != nil {
		t.Fatalf("valid bundle helper: %v", err)
	}
	for _, path := range []string{"helper", dir, link, filepath.Join(dir, "missing")} {
		if err := NewUSBAudioManager("", path, "").Apply(cfg); err == nil {
			t.Errorf("accepted unusable or untrusted helper %q", path)
		}
	}
	for _, mode := range []os.FileMode{0644, 0775, 0757} {
		if err := os.Chmod(helper, mode); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Apply(cfg); err == nil {
			t.Errorf("accepted new helper mode %o", mode)
		}
	}
	if got := NewUSBAudioManager("", "", "").scriptPath; got != "/usr/sbin/enginex-usb-audio" {
		t.Errorf("legacy helper changed to %q", got)
	}
}
