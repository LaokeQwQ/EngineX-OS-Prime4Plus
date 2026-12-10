package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestKeyShiftPadsDefaultPersistenceAndValidation(t *testing.T) {
	for _, tc := range []struct {
		dt, board string
	}{
		{"jc11s", "PRIME4PLUS"}, {"jp07", "SC5000"}, {"jp21", "SCLIVE4"},
	} {
		t.Run(tc.board, func(t *testing.T) {
			bjBoard(t, tc.dt)
			s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
			t.Cleanup(s.Close)
			srv := httptest.NewServer(s)
			t.Cleanup(srv.Close)

			confPath := filepath.Join(s.uiDir(), "settings.conf")
			conf := func() string {
				b, _ := os.ReadFile(confPath)
				return string(b)
			}

			// Default: KeyShiftPads=true, KeyShiftCue=1, and saving writes neither line.
			if code, v := uiPost(t, srv.URL, ""); code != 200 || !v.KeyShiftPads || v.KeyShiftCue != 1 {
				t.Fatalf("default: code=%d pads=%v cue=%d", code, v.KeyShiftPads, v.KeyShiftCue)
			}
			if strings.Contains(conf(), "key_shift_pads") || strings.Contains(conf(), "key_shift_cue") {
				t.Fatalf("default saved explicit lines:\n%s", conf())
			}

			// Disable keyShiftPads + change cue to 5 -> persists & survives reload.
			if code, v := uiPost(t, srv.URL, "keyShiftPads=0&keyShiftCue=5"); code != 200 || v.KeyShiftPads || v.KeyShiftCue != 5 {
				t.Fatalf("update off+cue5: code=%d pads=%v cue=%d", code, v.KeyShiftPads, v.KeyShiftCue)
			}
			if !strings.Contains(conf(), "key_shift_pads=0\n") || !strings.Contains(conf(), "key_shift_cue=5\n") {
				t.Fatalf("conf missing updated key_shift_*:\n%s", conf())
			}

			reloaded := New(Config{UIDir: s.uiDir(), StateDir: t.TempDir()}, nil)
			t.Cleanup(reloaded.Close)
			rv := reloaded.loadUI()
			if rv.KeyShiftPads || rv.KeyShiftCue != 5 {
				t.Fatalf("reloaded: pads=%v cue=%d", rv.KeyShiftPads, rv.KeyShiftCue)
			}

			// KeyShiftCue=0 (off = key-only live mode) via "0" or "off" works and saves key_shift_cue=0.
			if code, v := uiPost(t, srv.URL, "keyShiftCue=off"); code != 200 || v.KeyShiftCue != 0 {
				t.Fatalf("cue=off: code=%d cue=%d", code, v.KeyShiftCue)
			}
			if !strings.Contains(conf(), "key_shift_cue=0\n") {
				t.Fatalf("conf missing key_shift_cue=0:\n%s", conf())
			}

			// Invalid values rejected cleanly with HTTP 400.
			for _, bad := range []string{"keyShiftPads=maybe", "keyShiftCue=-1", "keyShiftCue=9", "keyShiftCue=abc"} {
				if code, _ := uiPost(t, srv.URL, bad); code != 400 {
					t.Fatalf("bad query %q returned %d, want 400", bad, code)
				}
			}

			// Reset to defaults -> removes key_shift_pads and key_shift_cue lines.
			if code, v := uiPost(t, srv.URL, "keyShiftPads=1&keyShiftCue=1"); code != 200 || !v.KeyShiftPads || v.KeyShiftCue != 1 {
				t.Fatalf("reset defaults: code=%d pads=%v cue=%d", code, v.KeyShiftPads, v.KeyShiftCue)
			}
			if strings.Contains(conf(), "key_shift_pads") || strings.Contains(conf(), "key_shift_cue") {
				t.Fatalf("reset left explicit lines:\n%s", conf())
			}
		})
	}
}

func TestSettingsCopyKeyShiftPadsAndCue(t *testing.T) {
	if !copyUIAllowed("keyShiftPads") || !copyUIAllowed("keyShiftCue") {
		t.Fatal("keyShiftPads or keyShiftCue missing from copyUIAllowed")
	}
	exported := copyUIExport(uiSettings{KeyShiftPads: false, KeyShiftCue: 7})
	if string(exported["keyShiftPads"]) != "false" || string(exported["keyShiftCue"]) != "7" {
		t.Fatalf("copy export mismatch: pads=%s cue=%s", exported["keyShiftPads"], exported["keyShiftCue"])
	}
	payload := map[string]json.RawMessage{
		"keyShiftPads": json.RawMessage("false"),
		"keyShiftCue":  json.RawMessage("3"),
	}
	for _, board := range []string{"PRIME4PLUS", "SC5000", "SCLIVE4"} {
		got, skipped, err := copyUIMerge(uiSettings{KeyShiftPads: true, KeyShiftCue: 1}, payload, board)
		if err != nil || got.KeyShiftPads || got.KeyShiftCue != 3 || slices.Contains(skipped, "keyShiftPads") || slices.Contains(skipped, "keyShiftCue") {
			t.Fatalf("%s: got pads=%v cue=%d skipped=%v err=%v", board, got.KeyShiftPads, got.KeyShiftCue, skipped, err)
		}
	}
	if _, _, err := copyUIMerge(uiSettings{KeyShiftPads: true, KeyShiftCue: 1}, map[string]json.RawMessage{"keyShiftCue": json.RawMessage("9")}, "PRIME4PLUS"); err == nil {
		t.Fatal("expected error for out-of-range keyShiftCue=9")
	}
}
