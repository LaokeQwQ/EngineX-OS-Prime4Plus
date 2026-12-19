package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadOnlyMediaMigrationAndThreeValues(t *testing.T) {
	cases := []struct {
		name      string
		initial   string
		wantMode  string
		wantConf  string
		absentKey bool
	}{
		{
			name:      "legacy_1_becomes_always",
			initial:   "lang=en\nread_only_media=1\nfx_off_on_load=1\n",
			wantMode:  "always",
			wantConf:  "read_only_media=always",
			absentKey: false,
		},
		{
			name:      "legacy_true_becomes_always",
			initial:   "read_only_media=true\n",
			wantMode:  "always",
			wantConf:  "read_only_media=always",
			absentKey: false,
		},
		{
			name:      "legacy_0_becomes_ask",
			initial:   "lang=es\nread_only_media=0\n",
			wantMode:  "ask",
			absentKey: true,
		},
		{
			name:      "legacy_false_becomes_ask",
			initial:   "read_only_media=false\n",
			wantMode:  "ask",
			absentKey: true,
		},
		{
			name:      "absent_defaults_to_ask",
			initial:   "lang=en\n",
			wantMode:  "ask",
			absentKey: true,
		},
		{
			name:      "normal_preserved",
			initial:   "read_only_media=normal\n",
			wantMode:  "normal",
			wantConf:  "read_only_media=normal",
			absentKey: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			confPath := filepath.Join(dir, "settings.conf")
			if err := os.WriteFile(confPath, []byte(tc.initial), 0644); err != nil {
				t.Fatal(err)
			}
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			defer s.Close()
			s.uiMu.Lock()
			got := s.loadUI()
			s.uiMu.Unlock()
			if got.ReadOnlyMedia != tc.wantMode {
				t.Fatalf("got ReadOnlyMedia=%q, want %q", got.ReadOnlyMedia, tc.wantMode)
			}
			raw, err := os.ReadFile(confPath)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if tc.absentKey {
				if strings.Contains(text, "read_only_media=") {
					t.Fatalf("expected legacy 0/false removed from settings.conf, got %q", text)
				}
			} else if !strings.Contains(text, tc.wantConf) {
				t.Fatalf("expected %q in migrated settings.conf, got %q", tc.wantConf, text)
			}
		})
	}

	// Single source of truth between deck /v1/enginex/ui and web console /api/ui.
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	for _, mode := range []string{"always", "normal", "ask"} {
		if code, v := uiPost(t, srv.URL, "readOnlyMedia="+mode); code != 200 || v.ReadOnlyMedia != mode {
			t.Fatalf("POST mode=%s -> code=%d got=%q", mode, code, v.ReadOnlyMedia)
		}
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var deck struct {
			ReadOnlyMedia string `json:"readOnlyMedia"`
		}
		if err := json.Unmarshal(b, &deck); err != nil || deck.ReadOnlyMedia != mode {
			t.Fatalf("GET /v1/enginex/ui after %s: err=%v got=%q body=%s", mode, err, deck.ReadOnlyMedia, b)
		}
	}
}

func TestMediaPromptBrokerFlows(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.mediaPrompt.timeout = 250 * time.Millisecond
	s.mediaPrompt.waitHold = 2 * time.Second
	s.mediaPrompt.grace = 80 * time.Millisecond
	srv := httptest.NewServer(s)
	defer srv.Close()

	postPrompt := func(ctx context.Context, drive string) (int, map[string]any) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/enginex/media/prompt?drive="+drive, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("prompt request failed: %v", err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 1. No UI waiter -> returns normal immediately without blocking boot.
	start := time.Now()
	code, out := postPrompt(context.Background(), "BOOT_USB")
	if code != 200 || out["choice"] != "normal" || out["reason"] != "no-ui" {
		t.Fatalf("no-ui prompt: code=%d out=%v", code, out)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("no-ui prompt stalled for %v", time.Since(start))
	}

	// 2. Active UI waiter -> DJ chooses Read-only, then Normal.
	for _, wantChoice := range []string{"ro", "normal"} {
		waitDone := make(chan *mediaPromptView, 1)
		go func() {
			resp, err := http.Get(srv.URL + "/v1/enginex/media/prompt/wait")
			if err != nil {
				waitDone <- nil
				return
			}
			defer resp.Body.Close()
			var body struct {
				Prompt *mediaPromptView `json:"prompt"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&body)
			waitDone <- body.Prompt
		}()
		// Give waiter a moment to register.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			s.mediaPrompt.mu.Lock()
			w := s.mediaPrompt.waiters
			s.mediaPrompt.mu.Unlock()
			if w > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		promptDone := make(chan map[string]any, 1)
		go func() {
			_, res := postPrompt(context.Background(), "CLUB_USB")
			promptDone <- res
		}()

		view := <-waitDone
		if view == nil || view.Drive != "CLUB_USB" || view.ID == "" {
			t.Fatalf("wait returned unexpected prompt: %+v", view)
		}
		resp, err := http.Post(srv.URL+"/v1/enginex/media/prompt/reply?id="+view.ID+"&choice="+wantChoice, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("reply status %d", resp.StatusCode)
		}

		res := <-promptDone
		if res["choice"] != wantChoice || res["reason"] != "reply" {
			t.Fatalf("prompt choice=%v want %s (full=%v)", res, wantChoice, res)
		}
	}

	// 3. Timeout picks Normal and notifies waiter to close popup.
	wait1 := make(chan *mediaPromptView, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/v1/enginex/media/prompt/wait")
		if err != nil {
			wait1 <- nil
			return
		}
		defer resp.Body.Close()
		var body struct {
			Prompt *mediaPromptView `json:"prompt"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		wait1 <- body.Prompt
	}()
	time.Sleep(20 * time.Millisecond)
	promptRes := make(chan map[string]any, 1)
	go func() {
		_, res := postPrompt(context.Background(), "IDLE_USB")
		promptRes <- res
	}()
	view := <-wait1
	if view == nil || view.Drive != "IDLE_USB" {
		t.Fatalf("timeout wait1: %+v", view)
	}
	// Hold a second wait with seen=view.ID; it must wake with nil when timeout fires.
	wait2 := make(chan *mediaPromptView, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/v1/enginex/media/prompt/wait?seen=" + view.ID)
		if err != nil {
			wait2 <- &mediaPromptView{ID: "err"}
			return
		}
		defer resp.Body.Close()
		var body struct {
			Prompt *mediaPromptView `json:"prompt"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		wait2 <- body.Prompt
	}()
	res := <-promptRes
	if res["choice"] != "normal" || res["reason"] != "timeout" {
		t.Fatalf("timeout result: %v", res)
	}
	if after := <-wait2; after != nil {
		t.Fatalf("expected waiter woken with nil prompt on timeout, got %+v", after)
	}

	// 4. Setting override ("always" / "normal") answers immediately without prompting.
	if code, _ := uiPost(t, srv.URL, "readOnlyMedia=always"); code != 200 {
		t.Fatalf("set always: %d", code)
	}
	if code, out := postPrompt(context.Background(), "ALWAYS_USB"); code != 200 || out["choice"] != "ro" || out["reason"] != "setting" {
		t.Fatalf("always prompt: %d %v", code, out)
	}
	if code, _ := uiPost(t, srv.URL, "readOnlyMedia=normal"); code != 200 {
		t.Fatalf("set normal: %d", code)
	}
	if code, out := postPrompt(context.Background(), "NORMAL_USB"); code != 200 || out["choice"] != "normal" || out["reason"] != "setting" {
		t.Fatalf("normal prompt: %d %v", code, out)
	}

	// 5. Cross-origin and invalid input rejected.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/enginex/media/prompt?drive=BAD_ORIGIN", nil)
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin status=%d, want 403", resp.StatusCode)
	}
	code, _ = postPrompt(context.Background(), "../escape")
	if code != http.StatusBadRequest {
		t.Fatalf("bad drive status=%d, want 400", code)
	}
}
