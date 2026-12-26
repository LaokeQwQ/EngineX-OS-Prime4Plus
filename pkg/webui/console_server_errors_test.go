package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// The Library Analyze and Cloud Storage cards of the Web Console showed the server's English answer in every
// language ("path must be inside the Engine library volume", `lstat …: no such file or directory`, `no playlist
// named "…"`, "cloud: googleDriveRedirectUri must be …"). The console now reads each answer a DJ can cause there
// through SRV_ERR / srvText into its own four-language text. The answers here are the server's real ones,
// produced by the real handlers where a test can reach them.
func TestConsoleShowsServerErrorsInItsLanguage(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	start := strings.Index(page, "const SRV_ERR=[")
	if start < 0 {
		t.Fatal("index.html has no SRV_ERR table: server answers show in English")
	}
	end := strings.Index(page[start:], "]];")
	if end < 0 {
		t.Fatal("SRV_ERR is not closed")
	}
	type rule struct {
		re  *regexp.Regexp
		key string
	}
	var rules []rule
	for _, m := range regexp.MustCompile(`\[/((?:\\.|[^/\\])+)/,'(\w+)'\]`).FindAllStringSubmatch(page[start:start+end+2], -1) {
		rules = append(rules, rule{regexp.MustCompile(m[1]), m[2]})
	}
	if len(rules) < 10 {
		t.Fatalf("SRV_ERR has %d rules", len(rules))
	}
	for _, want := range []string{
		"catch(e){notice(srvText(e.message))}",
		"$('analyzeState').textContent=srvText(err&&err.message)||t('analyzeFailed')",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %q", want)
		}
	}

	var answers []string
	// Library Analyze: the queue answer and the job's final error.
	h := newAnalyzerHarness(t)
	post := func(body map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v struct{ Error string }
		json.NewDecoder(resp.Body).Decode(&v)
		if resp.StatusCode != http.StatusBadRequest || v.Error == "" {
			t.Fatalf("%v: %d %q", body, resp.StatusCode, v.Error)
		}
		answers = append(answers, v.Error)
	}
	job := func(body map[string]any) {
		t.Helper()
		st := h.run(body)
		if st.State != "error" || st.Error == "" {
			t.Fatalf("%v: %+v", body, st)
		}
		answers = append(answers, st.Error)
	}
	post(map[string]any{"path": "Music/track.wav"})
	job(map[string]any{"path": filepath.Join(h.root, "No Such Folder")})
	job(map[string]any{"path": t.TempDir()})
	job(map[string]any{"path": filepath.Join(h.root, "Engine Library")})
	notes := filepath.Join(h.root, "Notes", "setlist.TXT")
	if err := os.MkdirAll(filepath.Dir(notes), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	job(map[string]any{"path": notes})
	h.importTrack("Set/a1.wav", "Alpha")
	h.importTrack("Set/b1.wav", "Beta")
	job(map[string]any{"path": h.root, "playlist": "Warm Up"})
	job(map[string]any{"path": h.root, "playlist_id": 987654})
	var betaID int64
	if err := h.db.QueryRow(`SELECT id FROM Playlist WHERE title='Beta'`).Scan(&betaID); err != nil {
		t.Fatal(err)
	}
	h.importTrack("Set/c1.wav", "GammaOne")
	h.importTrack("Set/c2.wav", "GammaTwo")
	if _, err := h.db.Exec(`UPDATE Playlist SET title='Gamma' WHERE title='GammaOne'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE Playlist SET title='Gamma',parentListId=? WHERE title='GammaTwo'`, betaID); err != nil {
		t.Fatal(err)
	}
	job(map[string]any{"path": h.root, "playlist": "Gamma"})
	// Answers a test cannot provoke cheaply, taken from the source so a reworded answer fails here.
	src, err := os.ReadFile("library_analysis.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"path must be a regular audio file or folder",
		"playlist analysis is not available for this library",
		"Engine still has this drive's library open",
	} {
		if !strings.Contains(string(src), strconv.Quote(s)) {
			t.Fatalf("library_analysis.go no longer answers %q", s)
		}
		answers = append(answers, s)
	}
	if !strings.Contains(string(src), `errors.New("folder contains more than 10000 entries")`) || maxAnalysisVisited != 10000 {
		t.Fatal("the folder limit answer changed")
	}
	answers = append(answers, fmt.Sprintf("folder contains more than %d entries", maxAnalysisVisited), errLibraryAnalysisQueueFull.Error())

	// Cloud Storage.
	clearCloudTestEnv(t)
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), AccessToken: "testing"}, nil)
	defer s.Close()
	long := strings.Repeat("x", 600)
	for _, body := range []string{
		`{"onedriveClientId":"` + long + `"}`,
		`{"googleDriveClientId":"` + long + `"}`,
		`{"googleDriveClientSecret":"` + long + `"}`,
		`{"googleDriveRedirectUri":"http://deck.example/oauth/google/callback"}`,
	} {
		w := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", body, true)
		var v struct{ Error string }
		json.Unmarshal(w.Body.Bytes(), &v)
		if w.Code != http.StatusBadRequest || v.Error == "" {
			t.Fatalf("%.60s: %d %s", body, w.Code, w.Body.String())
		}
		answers = append(answers, v.Error)
	}
	noState := New(Config{UIDir: t.TempDir(), AccessToken: "testing"}, nil)
	defer noState.Close()
	w := cloudWebReq(noState, http.MethodPost, "https://deck/api/cloud/config", `{"onedriveClientId":"abc"}`, true)
	var v struct{ Error string }
	json.Unmarshal(w.Body.Bytes(), &v)
	answers = append(answers, v.Error)
	cloudSrc, err := os.ReadFile("cloud_sources.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cloudSrc), `errors.New("cloud: could not save configuration")`) {
		t.Fatal("the cloud save answer changed")
	}
	answers = append(answers, "cloud: could not save configuration")

	// The other cards: each answer is checked against the line that writes it, so a reworded answer fails here.
	for _, c := range []struct{ file, source, answer string }{
		{"../providers/deezer.go", `errors.New("deezer: set a public user ID or open a playlist ID")`, "deezer: set a public user ID or open a playlist ID"},
		{"ui_login.go", `errors.New("a Spotify Client ID is 32 hex characters / `, "a Spotify Client ID is 32 hex characters / Spotify Client ID 应为 32 位十六进制"},
		{"relay_config.go", `errors.New("relay address must be https, or http on a private network")`, errInvalidRelayURL.Error()},
		{"server.go", `errors.New("playlist ID required")`, "playlist ID required"},
		{"tunnel.go", `errors.New("invalid cloudflare tunnel token")`, "invalid cloudflare tunnel token"},
		{"system_admin.go", `errors.New("invalid port: must be between 1 and 65535")`, "invalid port: must be between 1 and 65535"},
		{"system_admin.go", `errors.New("invalid port: reserved by EngineX services")`, "invalid port: reserved by EngineX services"},
		{"prepare.go", `errors.New("invalid prepare item")`, "invalid prepare item"},
		{"applemusic_helper.go", `errors.New("applemusic: use an http or https URL without credentials, query or fragment")`, "applemusic: use an http or https URL without credentials, query or fragment"},
		{"ui_settings.go", `errors.New("source is not logged in")`, "source is not logged in"},
		{"../providers/beatport.go", `fmt.Errorf("beatport: not logged in: %w", StatusError(401))`, "beatport: not logged in: provider: HTTP 401"},
		{"../providers/provider.go", `fmt.Errorf("provider: HTTP transport failed: %w", err)`, "provider: HTTP transport failed: dial tcp: lookup api.deezer.com: no such host"},
		{"tailscale.go", "", `Get "https://github.com/x/SHA256SUMS": dial tcp: lookup github.com on 192.0.2.1:53: connect: network is unreachable`},
	} {
		src, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), c.source) {
			t.Fatalf("%s no longer answers %q", c.file, c.answer)
		}
		answers = append(answers, c.answer)
	}

	placeholders := regexp.MustCompile(`\{\d\}`)
	for _, a := range answers {
		var hit *rule
		var groups []string
		for i := range rules {
			if m := rules[i].re.FindStringSubmatch(a); m != nil {
				hit, groups = &rules[i], m[1:]
				break
			}
		}
		if hit == nil {
			t.Errorf("no translation for the server answer %q", a)
			continue
		}
		t.Logf("%s <- %q", hit.key, a)
		langs := consoleTableRow(t, page, hit.key)
		for i, text := range langs {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s language %d is empty", hit.key, i)
			}
			for _, p := range placeholders.FindAllString(text, -1) {
				if n := int(p[1] - '0'); n >= len(groups) {
					t.Errorf("%s language %d uses %s, but the answer %q gives %d part(s)", hit.key, i, p, a, len(groups))
				}
			}
			if got, want := len(placeholders.FindAllString(text, -1)), len(groups); got != want {
				t.Errorf("%s language %d shows %d of the %d part(s) the answer %q names", hit.key, i, got, want, a)
			}
		}
	}
	// The format list stays the one the analyzer accepts, in every language.
	formats := strings.FieldsFunc(analyzer.AudioFormatsText, func(r rune) bool { return r == ',' || r == ' ' })
	for i, text := range consoleTableRow(t, page, "srvErrFormat") {
		for _, f := range formats {
			if f != "and" && !strings.Contains(text, f) {
				t.Errorf("srvErrFormat language %d misses %s", i, f)
			}
		}
	}
}
