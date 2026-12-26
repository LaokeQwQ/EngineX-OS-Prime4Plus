package webui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

func TestProlinkMediaGateDuringSettingsSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.conf")
	if err := os.WriteFile(path, []byte("prolink_share=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Exercise the real default callback, but never reach socket setup.
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{Root: filepath.Join(dir, "absent")}}, nil)
	defer s.Close()
	enabled := s.prolinkExport.DisplayMediaCache().Enabled
	check := func(want bool) {
		t.Helper()
		// saveUI holds uiMu while it stops the exporter and joins observeLoop.
		// An in-flight observation must be able to finish its gate check.
		s.uiMu.Lock()
		done := make(chan bool, 1)
		go func() { done <- enabled() }()
		select {
		case got := <-done:
			s.uiMu.Unlock()
			if got != want {
				t.Fatalf("media enabled = %t, want %t", got, want)
			}
		case <-time.After(time.Second):
			s.uiMu.Unlock()
			<-done
			t.Fatal("export observer waited on uiMu while the settings writer waits on the observer")
		}
	}
	save := func(on bool) error {
		s.uiMu.Lock()
		defer s.uiMu.Unlock()
		v := s.loadUI()
		v.ProlinkShare = on
		return s.saveUI(v)
	}
	check(true)
	for _, on := range []bool{false, true, false} {
		if err := save(on); err != nil {
			t.Fatal(err)
		}
		check(on)
	}
	// Failed opt-in must restore the previous OFF state.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := save(true); err == nil {
		t.Fatal("expected settings write to fail")
	}
	check(false)
}

func TestProlinkMediaGateHonorsCustomCache(t *testing.T) {
	cache := &prolink.MediaCache{Dir: t.TempDir(), Enabled: func() bool { return true }}
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), ProlinkExport: prolink.ExportConfig{MediaCache: cache}}, nil)
	defer s.Close()
	if got := s.prolinkExport.DisplayMediaCache(); got != cache || !got.Enabled() || s.ProlinkShareEnabled() {
		t.Fatal("custom media gate overridden by default OFF setting")
	}
}
