package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func TestAnalyzerServiceUsesSeparateInteractiveGuard(t *testing.T) {
	for _, bg := range []*resourceguard.Guard{
		nil,
		resourceguard.New(resourceguard.DefaultConfig()),
		resourceguard.New(resourceguard.Config{Disabled: true}),
	} {
		want := resourceguard.InteractiveAnalysisConfig()
		if want.CPU != 3 || len(want.CPUs) != 0 || want.ThrottleWork != 0 || want.ThrottleSleep != 0 {
			t.Fatalf("interactive guard must stay unthrottled on CPU3 without multi-CPU mask: %+v", want)
		}
		var before resourceguard.Config
		if bg != nil {
			before = bg.Config()
			want.Disabled = before.Disabled
		}
		svc := newAnalyzerService(nil, nil, "", bg)
		if svc.interactiveG == nil {
			t.Fatal("foreground guard is missing")
		}
		if svc.interactiveG == bg || !reflect.DeepEqual(svc.interactiveG.Config(), want) {
			t.Fatalf("foreground guard=%v, shares background=%v; want %v and a separate instance", svc.interactiveG.Config(), svc.interactiveG == bg, want)
		}
		if bg != nil && !reflect.DeepEqual(bg.Config(), before) {
			t.Fatal("constructing the service changed the background guard")
		}
	}
}

type interactiveGuardRecorder struct{ *httptest.ResponseRecorder }

func (interactiveGuardRecorder) SetWriteDeadline(time.Time) error { return nil }

func TestAnalyzerRequestsUseInteractiveGuardAndKeepBatchYield(t *testing.T) {
	_, root, _ := testlibrary.Create(t)
	file := filepath.Join(root, "Music", "guard.wav")
	writeSilentWAV(t, file, 6)
	bg := resourceguard.New(resourceguard.Config{Disabled: true})
	oldAnalyze := analyzeTrackProgress
	t.Cleanup(func() { analyzeTrackProgress = oldAnalyze })
	for _, source := range []string{"engine-load", "explicit-analyze"} {
		svc := newAnalyzerService(nil, nil, "", bg)
		s := &Server{
			cfg:      Config{AnalyzerRoots: []string{root}},
			jobs:     &Jobs{p: Pipeline{Guard: bg}, aiBeatgrid: func() bool { return true }},
			analyzer: svc,
		}
		called := false
		analyzeTrackProgress = func(_ *Jobs, _ string, _ *resourceguard.Throttle, _ func([]byte) error) (*NativeTrackAnalysis, error) {
			called = true
			wantLoads := int32(0)
			if source == "engine-load" {
				wantLoads = 1
			}
			if loads := s.analyzerDeckLoads.Load(); loads != wantLoads {
				t.Errorf("%s: active deck loads = %d, want %d", source, loads, wantLoads)
			}
			return nil, errNoGrid
		}
		body, err := json.Marshal(analyzerTrackRequest{Path: file, Source: source})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, AnalyzerTrackRoute, bytes.NewReader(body))
		req.Header.Set(analyzerStreamHeader, analyzerStreamValue)
		w := interactiveGuardRecorder{httptest.NewRecorder()}
		s.serveAnalyzerTrack(w, req)
		if !called || w.Code != http.StatusUnprocessableEntity || !bytes.Contains(w.Body.Bytes(), []byte("no beat grid found")) {
			t.Fatalf("%s: called=%v HTTP %d %s", source, called, w.Code, w.Body)
		}
		if got := svc.interactiveG.LastReport().Degraded; !reflect.DeepEqual(got, []string{"resource guard disabled"}) {
			t.Errorf("%s: foreground did not run under disabled guard: %v", source, got)
		}
		if got := bg.LastReport(); got.TID != 0 || len(got.Degraded) != 0 || s.analyzerDeckLoads.Load() != 0 {
			t.Errorf("%s: background guard or yield counter was not left alone: %+v", source, got)
		}
	}
}
