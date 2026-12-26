package stemsproc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// #507: stems-processor reads the Web Console's Stems quality and asks a LAN or Server renderer for High only when
// that renderer lists it; the receipt names the model that made the Stems.
func TestReadStemsQuality(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.conf")
	env := func(k string) string {
		if k == "ENGINEX_UI_SETTINGS" {
			return path
		}
		return ""
	}
	if got := readStemsQuality(env); got != stems.QualityStandard {
		t.Fatalf("no file: %q", got)
	}
	for body, want := range map[string]string{
		"stems_target=lan\n":                             stems.QualityStandard,
		"stems_target=lan\nstems_quality=high\n":         stems.QualityHigh,
		"stems_quality=bogus\n":                          stems.QualityStandard,
		"stems_quality=high\nstems_quality=standard\n":   stems.QualityStandard,
		"quality=flac\nstems_quality=high\nplayhead=1\n": stems.QualityHigh,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readStemsQuality(env); got != want {
			t.Fatalf("%q: %q, want %q", body, got, want)
		}
		if strings.Contains(body, "stems_target=lan") && readStemsTarget(env) != stemsTargetLAN {
			t.Fatalf("%q: stems_target lost", body)
		}
	}
}

func TestLANRenderUsesHighOnlyWhenOffered(t *testing.T) {
	exe, _ := os.Executable()
	t.Setenv("STEMS_TEST_WORKER", "1")
	for _, c := range []struct {
		name      string
		wanted    string
		offered   []string // what the deck's discovery saw
		renderer  []string // what the renderer has installed
		wantModel string
	}{
		{"high chosen and offered", stems.QualityHigh, []string{"standard", "high"}, []string{"standard", "high"}, stems.ModelHigh},
		{"high chosen, not offered", stems.QualityHigh, []string{"standard"}, []string{"standard"}, stems.ModelStandard},
		{"high chosen, older renderer", stems.QualityHigh, nil, []string{"standard", "high"}, stems.ModelStandard},
		{"standard chosen", stems.QualityStandard, []string{"standard", "high"}, []string{"standard", "high"}, stems.ModelStandard},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := &stems.Backend{Worker: []string{exe}, Slot: make(chan struct{}, 1), Log: os.Stderr, Name: stems.Neural, Qualities: c.renderer}
			srv := httptest.NewServer(http.HandlerFunc(b.ServeHTTP))
			defer srv.Close()
			find := func(context.Context) (stems.LANState, bool) {
				return stems.LANState{Endpoint: srv.URL, Hostname: "studio-pc.local", Backend: stems.Neural, Qualities: c.offered}, true
			}
			ctx, cancel := context.WithTimeout(withWantedQuality(context.Background(), c.wanted), 20*time.Second)
			defer cancel()
			var out bytes.Buffer
			var got stems.RenderReceipt
			if err := runTargetWithReceipt(ctx, stemsTargetLAN, stems.Client{}, find, noLocal(t), strings.NewReader(engineInput(4)), &out,
				func(r stems.RenderReceipt) { got = r }); err != nil {
				t.Fatal(err)
			}
			if got.Model != c.wantModel || got.Engine != stems.EngineHTDemucs || got.Fallback {
				t.Fatalf("receipt %+v, want model %s", got, c.wantModel)
			}
		})
	}
}
