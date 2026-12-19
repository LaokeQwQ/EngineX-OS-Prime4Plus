package stemsproc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

func TestRunTargetWithReceiptRecordsLocalAndLANEngines(t *testing.T) {
	// 1. Local target records hpss / local-stft / local / deck.
	in := engineInput(2)
	var out bytes.Buffer
	var gotLocal stems.RenderReceipt
	if err := runTargetWithReceipt(context.Background(), stemsTargetLocal, stems.Client{}, nil, stems.LocalRender, strings.NewReader(in), &out, func(r stems.RenderReceipt) {
		gotLocal = r
	}); err != nil {
		t.Fatal(err)
	}
	if gotLocal.Engine != stems.EngineHPSS || gotLocal.Target != stemsTargetLocal || gotLocal.Host != "deck" || gotLocal.CompletedAt == 0 {
		t.Fatalf("unexpected local receipt: %+v", gotLocal)
	}

	// 2. LAN target records htdemucs / lan / hostname.
	exe, _ := os.Executable()
	t.Setenv("STEMS_TEST_WORKER", "1")
	b := &stems.Backend{Worker: []string{exe}, Slot: make(chan struct{}, 1), Log: os.Stderr}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out.Reset()
	var gotLAN stems.RenderReceipt
	find := func(context.Context) (stems.LANState, bool) {
		return stems.LANState{Endpoint: srv.URL, Hostname: "studio-pc.local", Backend: stems.Neural}, true
	}
	if err := runTargetWithReceipt(ctx, stemsTargetLAN, stems.Client{}, find, noLocal(t), strings.NewReader(engineInput(4)), &out, func(r stems.RenderReceipt) {
		gotLAN = r
	}); err != nil {
		t.Fatal(err)
	}
	if gotLAN.Engine != stems.EngineHTDemucs || gotLAN.Target != stemsTargetLAN || gotLAN.Host != "studio-pc.local" || gotLAN.Fallback {
		t.Fatalf("unexpected LAN receipt: %+v", gotLAN)
	}
}

func TestRunTargetWithReceiptFallbackLabelsLocalFallback(t *testing.T) {
	// Simulate a remote backend that passes /info probe as htdemucs, then breaks
	// mid-stream after replayable bytes so Proxy triggers stems.Fallback -> on-deck HPSS.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"backend":"htdemucs","aac2":false,"busy":false}`))
			return
		}
		// Consume enough of the request body so stdinMux commits past replayLimit,
		// then fail with 500 so stems.Proxy executes stems.Fallback (on-deck local).
		buf := make([]byte, 32*1024)
		for {
			if _, err := r.Body.Read(buf); err != nil {
				break
			}
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out bytes.Buffer
	var got stems.RenderReceipt
	client := stems.Client{Endpoint: srv.URL, Source: "server"}
	if err := runTargetWithReceipt(ctx, stemsTargetServer, client, nil, stems.LocalRender, strings.NewReader(engineInput(2)), &out, func(r stems.RenderReceipt) {
		got = r
	}); err != nil {
		t.Fatal(err)
	}
	if got.Engine != stems.EngineHPSS {
		t.Fatalf("fallback Engine = %q, want %q (receipt=%+v)", got.Engine, stems.EngineHPSS, got)
	}
	if got.Fallback {
		if got.Backend != stems.BackendLocalFallback || got.RequestedBackend != stems.EngineHTDemucs {
			t.Fatalf("fallback receipt should record Backend=local-fallback and RequestedBackend=htdemucs, got %+v", got)
		}
	}
}
