package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #511: the Stems FX pads are off by default, saved as stems_fx=1 for the hook, and offered on every model without Engine's own.
func TestStemsFXSetting(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.StemsFX || strings.Contains(conf(), "stems_fx") {
		t.Fatalf("default: code=%d on=%v conf=%q", code, v.StemsFX, conf())
	}
	if code, v := uiPost(t, srv.URL, "stemsFx=1"); code != 200 || !v.StemsFX || !strings.Contains(conf(), "\nstems_fx=1\n") {
		t.Fatalf("on: code=%d on=%v conf=%q", code, v.StemsFX, conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	if !fresh.loadUI().StemsFX {
		t.Fatal("not restored from settings.conf")
	}
	fresh.Close()
	for _, bad := range []string{"stemsFx=maybe", "stemsFx=2", "stemsFx="} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}
	if code, v := uiPost(t, srv.URL, "stemsFx=0"); code != 200 || v.StemsFX || strings.Contains(conf(), "stems_fx") {
		t.Fatalf("off: code=%d on=%v conf=%q", code, v.StemsFX, conf())
	}
}

func TestStemsFXModels(t *testing.T) {
	for board, want := range map[string]bool{
		"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true, "PRIME4": true, "PRIME2": true, "PRIMEGO": true, "MIXSTREAMPRO": true,
		"SCLIVE4": true, "SCLIVE2": true, "PRIME4PLUS": true, "PRIMEGOPLUS": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true,
		"PRIME4G2": false, "SYSTEMONE": false, // Hardware reason: the 64-bit models have Engine's own Stems FX pads.
	} {
		if got := boardCapabilities(board).StemsFX; got != want {
			t.Errorf("%s StemsFX=%v, want %v", board, got, want)
		}
		got, skipped, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"stemsFx": json.RawMessage("true")}, board)
		if err != nil || got.StemsFX != want || (len(skipped) == 0) != want {
			t.Errorf("%s copy: on=%v skipped=%v err=%v, want on=%v", board, got.StemsFX, skipped, err, want)
		}
	}
}
