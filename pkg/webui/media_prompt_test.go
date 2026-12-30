package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
			name:      "legacy_0_becomes_normal",
			initial:   "lang=es\nread_only_media=0\n",
			wantMode:  "normal",
			absentKey: true,
		},
		{
			name:      "legacy_false_becomes_normal",
			initial:   "read_only_media=false\n",
			wantMode:  "normal",
			absentKey: true,
		},
		{
			// The question holds the drive back until it is answered, 10 s at most: only for a DJ who chose it (#466).
			name:      "absent_defaults_to_normal",
			initial:   "lang=en\n",
			wantMode:  "normal",
			absentKey: true,
		},
		{
			name:      "ask_preserved",
			initial:   "read_only_media=ask\n",
			wantMode:  "ask",
			wantConf:  "read_only_media=ask",
			absentKey: false,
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
		// The mount hook reads the file, not the service: what is not the default stands there.
		conf, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if stands := strings.Contains(string(conf), "read_only_media="+mode+"\n"); stands != (mode != "normal") {
			t.Fatalf("settings.conf after %s: %q", mode, conf)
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
	if code, _ := uiPost(t, srv.URL, "readOnlyMedia=ask"); code != 200 {
		t.Fatalf("set ask: %d", code)
	}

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

// #466: a drive that is in at power-on is mounted before the deck's page is up, so nobody can be asked about it. What the DJ answered the last time
// stands then, and also when he does not answer: the mount hook sends it along.
func TestMediaPromptWithoutAnAnswerIsAsTheLastTime(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.mediaPrompt.timeout = 150 * time.Millisecond
	s.mediaPrompt.waitHold = 2 * time.Second
	s.mediaPrompt.grace = 50 * time.Millisecond
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "readOnlyMedia=ask"); code != 200 {
		t.Fatalf("set ask: %d", code)
	}
	get := func(url string, post bool) map[string]any {
		do := http.Get
		if post {
			do = func(u string) (*http.Response, error) { return http.Post(u, "", nil) }
		}
		resp, err := do(srv.URL + url)
		if err != nil {
			t.Error(err)
			return nil
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	for last, want := range map[string]string{"ro": "ro", "normal": "normal", "": "normal", "x": "normal"} {
		if out := get("/v1/enginex/media/prompt?drive=USB&last="+last, true); out["choice"] != want || out["reason"] != "no-ui" {
			t.Errorf("no page yet, last %q: %v", last, out)
		}
	}
	// The page is there, the DJ does not touch the question: it says what will happen, and that happens.
	seen := make(chan map[string]any, 1)
	go func() { seen <- get("/v1/enginex/media/prompt/wait", false) }()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		s.mediaPrompt.mu.Lock()
		n := s.mediaPrompt.waiters
		s.mediaPrompt.mu.Unlock()
		if n > 0 {
			break
		}
	}
	if out := get("/v1/enginex/media/prompt?drive=USB&last=ro", true); out["choice"] != "ro" || out["reason"] != "timeout" {
		t.Errorf("no answer in time: %v", out)
	}
	if view, _ := (<-seen)["prompt"].(map[string]any); view["last"] != "ro" || view["drive"] != "USB" {
		t.Errorf("the question does not say what happens without an answer: %v", view)
	}
}

// Two drives go in together: the hook of the second waits from then on, 12 s at most, and mounts the drive. Its question promised 10 s of its own.
func TestMediaPromptOfASecondDrivePromisesNoTimeTheHookDoesNotGive(t *testing.T) {
	b := &mediaPromptBroker{}
	question := func(drive string, ago time.Duration) *mediaPromptEntry {
		return &mediaPromptEntry{id: drive, drive: drive, last: "ro", asked: time.Now().Add(-ago), choice: make(chan string, 1)}
	}
	first, second := question("A", 4*time.Second), question("B", 4*time.Second)
	b.active, b.queue = first, []*mediaPromptEntry{second}
	b.mu.Lock()
	b.removeLocked(first) // answered after 4 s
	view := b.currentViewLocked()
	b.mu.Unlock()
	if view == nil || view.Drive != "B" || view.TimeoutMs > 8000 || view.TimeoutMs < 7000 {
		t.Fatalf("the hook gives up in 8 s: %+v", view)
	}
	// Nobody touched the first for 10 s: a question for the last moment helps nobody, the drive goes in as the last time.
	b = &mediaPromptBroker{waiters: 1}
	b.active = question("A", 10*time.Second)
	type answer struct{ choice, reason string }
	got := make(chan answer, 2)
	for _, drive := range []string{"B", "C"} {
		go func() {
			choice, reason := b.ask(t.Context(), nil, drive, "ro")
			got <- answer{choice, reason}
		}()
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.mu.Lock()
		n := len(b.queue)
		b.mu.Unlock()
		if n == 2 {
			break
		}
	}
	b.mu.Lock()
	for _, e := range b.queue {
		e.asked = b.active.asked
	}
	b.removeLocked(b.active)
	view = b.currentViewLocked()
	b.mu.Unlock()
	for range 2 {
		select {
		case a := <-got:
			if a != (answer{"ro", "timeout"}) {
				t.Errorf("no time left: %v", a)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a drive still waits for its turn")
		}
	}
	if view != nil {
		t.Errorf("a question nobody can answer in time: %+v", view)
	}
}

// What the page was told is taken is taken, however late it came.
func TestMediaPromptAnswerAsTheTimeRunsOut(t *testing.T) {
	b := &mediaPromptBroker{waiters: 1, timeout: time.Millisecond}
	taken := 0
	for i := range 3000 {
		type answer struct{ choice, reason string }
		got := make(chan answer, 1)
		go func() {
			choice, reason := b.ask(t.Context(), nil, "USB", "normal")
			got <- answer{choice, reason}
		}()
		id := ""
		for id == "" && len(got) == 0 {
			b.mu.Lock()
			if b.active != nil {
				id = b.active.id
			}
			b.mu.Unlock()
		}
		for at := time.Now(); time.Since(at) < time.Duration(900+i%200)*time.Microsecond; {
		}
		ok := b.reply(id, "ro")
		if a := <-got; ok != (a == answer{"ro", "reply"}) {
			t.Fatalf("round %d: the page was told %v, the drive got %v", i, ok, a)
		}
		if ok {
			taken++
		}
	}
	if taken == 0 {
		t.Fatal("no answer in time at all")
	}
}

// The service starts anew while a question is on the screen: a tap on that must not answer for the drive that is asked about next.
func TestMediaPromptOfAnEarlierStartAnswersNothing(t *testing.T) {
	ask := func() (*mediaPromptBroker, string) {
		b := &mediaPromptBroker{waiters: 1}
		go b.ask(t.Context(), nil, "USB", "normal")
		for {
			b.mu.Lock()
			if b.active != nil {
				defer b.mu.Unlock()
				return b, b.active.id
			}
			b.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}
	_, old := ask()
	b, now := ask()
	if old == now || b.reply(old, "ro") {
		t.Fatalf("the question %s of the service before is the same as %s", old, now)
	}
}

// #466: Engine's Qt opens no file for a page, so the page asks which drives are mounted read-only.
func TestReadOnlyDrivesFromTheKernelsList(t *testing.T) {
	const mounts = `22 1 0:20 / / ro,relatime shared:1 - squashfs /dev/root ro
31 22 179:9 / /data rw,nosuid - ext4 /dev/mmcblk1p9 rw
40 22 8:1 / /media/LOCKED ro,nosuid,nodev shared:7 - vfat /dev/sda1 ro,utf8
41 40 179:9 /enginex/hfs-libraries/x /media/LOCKED/Engine\040Library rw,nosuid shared:8 - ext4 /dev/mmcblk1p9 rw
42 22 8:17 / /media/MY\040USB\0402 rw,nosuid master:3 - exfat /dev/sdb1 ro
43 22 8:33 / /media/NORMAL rw,nosuid - vfat /dev/sdc1 rw
44 22 8:49 / /media/TWICE ro - vfat /dev/sdd1 ro
45 22 8:50 / /media/TWICE rw - vfat /dev/sdd2 rw
46 22 0:55 / /media/Ünïcode-ガラス ro - fuseblk /dev/sde1 rw
47 22 8:65 / /media/back\134slash ro shared:9 master:2 - vfat /dev/sdf1 ro
49 22 8:81 / /media/FULL ro,nosuid shared:9 - vfat /dev/sdg1 rw,utf8
50 49 0:61 / /media/FULL ro,nosuid shared:10 - tmpfs enginex-hfs-view ro,mode=755
51 50 179:9 /enginex/hfs-libraries/y /media/FULL/Engine\040Library rw,nosuid shared:8 - ext4 /dev/mmcblk1p9 rw
52 22 8:97 / /media/FULL\0402 ro - exfat /dev/sdh1 rw,utf8
53 22 8:97 / /media/FULL\0402 ro - exfat /dev/sdh1 rw,utf8
54 22 8:98 / /media/WAS\040FULL ro - exfat /dev/sdi1 rw
55 22 8:99 / /media/WAS\040FULL rw - exfat /dev/sdi1 rw
48 22 8:66 / /media/cut ro - vfat
short line`
	want := []string{"/media/LOCKED", "/media/MY USB 2", "/media/Ünïcode-ガラス", `/media/back\slash`, "/media/FULL", "/media/FULL 2"}
	got, full := readOnlyDrives(mounts)
	if !slices.Equal(got, want) {
		t.Errorf("read-only: %q, want %q", got, want)
	}
	if want := []string{"/media/FULL", "/media/FULL 2"}; !slices.Equal(full, want) {
		t.Errorf("full: %q, want %q", full, want)
	}
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	for _, h := range []http.Handler{s, newTidalGateway(s)} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/enginex/media/read-only", nil)
		req.RemoteAddr = "127.0.0.1:50000" // the deck's own page
		h.ServeHTTP(rec, req)
		if body := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || !strings.HasPrefix(body, `{"drives":[`) || !strings.Contains(body, `"full":[`) {
			t.Errorf("answer %d %s", rec.Code, body)
		}
	}
}
