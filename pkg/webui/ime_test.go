package webui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/pinyin"
)

func imeGetJSON(t *testing.T, base, path string, wantCode int, out any) []byte {
	t.Helper()
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantCode {
		t.Fatalf("GET %s: status=%d want=%d body=%s", path, resp.StatusCode, wantCode, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			t.Fatalf("GET %s: unmarshal %q: %v", path, body, err)
		}
	}
	return body
}

func imePostJSON(t *testing.T, base, path, contentType, body string, wantCode int) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantCode {
		t.Fatalf("POST %s: status=%d want=%d body=%s", path, resp.StatusCode, wantCode, respBody)
	}
	return respBody
}

func TestIMECandidatesPredictAndCommitHTTP(t *testing.T) {
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. Exact full pinyin + JSON shape
	var res pinyin.QueryResult
	raw := imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=nihao&fuzzy=1&correct=1&limit=24", 200, &res)
	if !strings.Contains(string(raw), `"corrected":""`) {
		t.Fatalf("expected corrected field in JSON: %s", raw)
	}
	if res.Query != "nihao" || res.Preedit != "ni'hao" || len(res.Candidates) == 0 || res.Candidates[0].Text != "你好" || res.Candidates[0].Consumed != 5 {
		t.Fatalf("unexpected nihao result: %+v", res)
	}

	// 2. DJ booth 简拼 terms
	for q, want := range map[string]string{
		"zjl":  "周杰伦",
		"qhc":  "青花瓷",
		"yng":  "越南鼓",
		"yxg":  "原乡鼓",
		"dyrg": "抖音热歌",
		"czwq": "车载舞曲",
		"sf":   "司凤",
	} {
		var r pinyin.QueryResult
		imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q="+q, 200, &r)
		if len(r.Candidates) == 0 || r.Candidates[0].Text != want {
			t.Errorf("q=%s top=%+v want=%s", q, r.Candidates[:min(3, len(r.Candidates))], want)
		}
	}

	// 3. Typo correction hint
	var typo pinyin.QueryResult
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=nihoa&correct=1", 200, &typo)
	if len(typo.Candidates) == 0 || typo.Candidates[0].Text != "你好" || typo.Corrected != "nihao" {
		t.Fatalf("typo result: %+v", typo)
	}

	// 4. Fuzzy toggle via query param
	var fuzzyOn, fuzzyOff pinyin.QueryResult
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=lanjing&fuzzy=1", 200, &fuzzyOn)
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=lanjing&fuzzy=0&correct=0", 200, &fuzzyOff)
	foundOn := false
	for _, c := range fuzzyOn.Candidates {
		if c.Text == "南京" {
			foundOn = true
			break
		}
	}
	if !foundOn {
		t.Fatalf("fuzzy=1 missing 南京: %+v", fuzzyOn.Candidates)
	}
	for _, c := range fuzzyOff.Candidates {
		if c.Text == "南京" {
			t.Fatalf("fuzzy=0 unexpectedly returned 南京: %+v", fuzzyOff.Candidates)
		}
	}

	// 5. Prediction endpoint
	var pred struct {
		Prev        string   `json:"prev"`
		Predictions []string `json:"predictions"`
	}
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/predict?prev="+url.QueryEscape("周杰伦")+"&limit=16", 200, &pred)
	if pred.Prev != "周杰伦" || !slices.Contains(pred.Predictions, "青花瓷") {
		t.Fatalf("predict(周杰伦) = %+v", pred)
	}
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/predict?prev="+url.QueryEscape("抖音")+"&limit=16", 200, &pred)
	if !slices.Contains(pred.Predictions, "热歌") {
		t.Fatalf("predict(抖音) = %+v", pred)
	}
}

func TestIMECommitUserMemoryAndRestartPersistence(t *testing.T) {
	uiDir := t.TempDir()
	stateDir := t.TempDir()

	func() {
		s1 := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir}, nil)
		defer s1.Close()
		srv1 := httptest.NewServer(s1)
		defer srv1.Close()

		// Commit via query params (as QML XHR does): promote 福建 over 附件, and 独家 over 大家.
		imePostJSON(t, srv1.URL, "/v1/enginex/ime/commit?text="+url.QueryEscape("福建")+"&pinyin="+url.QueryEscape("fu jian"), "", "", 200)
		imePostJSON(t, srv1.URL, "/v1/enginex/ime/commit?text="+url.QueryEscape("独家"), "", "", 200)

		// Commit custom user-composed phrase + bigram via JSON body.
		imePostJSON(t, srv1.URL, "/v1/enginex/ime/commit", "application/json", `{"text":"老柯电音","pinyin":"lao ke dian yin","prev":"播放"}`, 200)
		imePostJSON(t, srv1.URL, "/v1/enginex/ime/commit", "application/json", `{"text":"稻香","pinyin":"dao xiang","prev":"周杰伦"}`, 200)
		imePostJSON(t, srv1.URL, "/v1/enginex/ime/commit", "application/json", `{"text":"稻香","pinyin":"dao xiang","prev":"周杰伦"}`, 200)

		// Verify ime-user-dict.json was persisted inside stateDir.
		dictPath := filepath.Join(stateDir, "ime-user-dict.json")
		if st, err := os.Stat(dictPath); err != nil || st.Size() == 0 {
			t.Fatalf("expected persisted user dict at %s: err=%v", dictPath, err)
		}
	}()

	// Fresh Server instance pointing at the same StateDir must restore learned promotion & bigrams.
	s2 := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir}, nil)
	defer s2.Close()
	srv2 := httptest.NewServer(s2)
	defer srv2.Close()

	for q, want := range map[string]string{
		"fujian":       "福建",
		"fj":           "福建",
		"dj":           "独家",
		"laokedianyin": "老柯电音",
		"lkdy":         "老柯电音",
	} {
		var r pinyin.QueryResult
		imeGetJSON(t, srv2.URL, "/v1/enginex/ime/candidates?q="+q, 200, &r)
		if len(r.Candidates) == 0 || r.Candidates[0].Text != want {
			t.Errorf("after restart q=%s top=%+v want=%s", q, r.Candidates[:min(4, len(r.Candidates))], want)
		}
	}

	var pred struct {
		Predictions []string `json:"predictions"`
	}
	imeGetJSON(t, srv2.URL, "/v1/enginex/ime/predict?prev="+url.QueryEscape("周杰伦"), 200, &pred)
	if len(pred.Predictions) == 0 || pred.Predictions[0] != "稻香" {
		t.Fatalf("after restart predict(周杰伦) = %v, want 稻香 at #1", pred.Predictions)
	}
	imeGetJSON(t, srv2.URL, "/v1/enginex/ime/predict?prev="+url.QueryEscape("播放"), 200, &pred)
	if len(pred.Predictions) == 0 || pred.Predictions[0] != "老柯电音" {
		t.Fatalf("after restart predict(播放) = %v, want 老柯电音 at #1", pred.Predictions)
	}
}

func TestIMESecurityLoopbackAndValidation(t *testing.T) {
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Remote IP and tunnel-relayed loopback must be rejected with 403.
	for _, ep := range []struct {
		method, path string
	}{
		{http.MethodGet, "/v1/enginex/ime/candidates?q=nihao"},
		{http.MethodGet, "/v1/enginex/ime/predict?prev=你好"},
		{http.MethodPost, "/v1/enginex/ime/commit?text=你好"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		req.RemoteAddr = "192.0.2.9:4321"
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("remote %s %s: status=%d want=403", ep.method, ep.path, rec.Code)
		}

		relayed := httptest.NewRequest(ep.method, ep.path, nil)
		relayed.RemoteAddr = "127.0.0.1:4321"
		relayed.Header.Set("Cf-Connecting-Ip", "198.51.100.1")
		rec2 := httptest.NewRecorder()
		s.ServeHTTP(rec2, relayed)
		if rec2.Code != http.StatusForbidden {
			t.Errorf("relayed %s %s: status=%d want=403", ep.method, ep.path, rec2.Code)
		}
	}

	// Input validation on loopback returns 400.
	srv := httptest.NewServer(s)
	defer srv.Close()
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=nihao&fuzzy=maybe", 400, nil)
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=nihao&correct=nope", 400, nil)
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=nihao&limit=0", 400, nil)
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/predict?prev=你好&limit=-1", 400, nil)
	imePostJSON(t, srv.URL, "/v1/enginex/ime/commit", "application/json", `{"text":""}`, 400)
	imePostJSON(t, srv.URL, "/v1/enginex/ime/commit", "application/json", `{"unknown":1}`, 400)
	for _, body := range []string{
		`{"text":"ok","unknown":1}`,
		`{"text":"ok"} {}`,
		`{"text":"` + strings.Repeat("a", imeMaxTextBytes+1) + `"}`,
		`{"text":"ok","pinyin":"` + strings.Repeat("a", imeMaxPinyinBytes+1) + `"}`,
		`{"text":"ok","prev":"` + strings.Repeat("a", imeMaxTextBytes+1) + `"}`,
		`{"text":"ok"}` + strings.Repeat(" ", imeMaxBodyBytes),
	} {
		imePostJSON(t, srv.URL, "/v1/enginex/ime/commit", "application/json", body, 400)
	}
}

func TestIMEUISettingsPersistenceAndIndexControls(t *testing.T) {
	uiDir := t.TempDir()
	stateDir := t.TempDir()
	s := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	// Defaults: imeMode="native", imeFuzzy=true (omitted from settings.conf).
	code, v := uiPost(t, srv.URL, "")
	if code != 200 || v.ImeMode != "native" || !v.ImeFuzzy {
		t.Fatalf("defaults: code=%d imeMode=%q imeFuzzy=%v", code, v.ImeMode, v.ImeFuzzy)
	}
	readConf := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(uiDir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	conf := readConf()
	for _, key := range []string{"ime_mode=", "ime_fuzzy="} {
		if strings.Contains("\n"+conf, "\n"+key) {
			t.Fatalf("default settings.conf unexpectedly wrote %s:\n%s", key, conf)
		}
	}

	// Update to imeMode=zh & imeFuzzy=0 -> written to settings.conf and respected by IME endpoint default.
	code, v = uiPost(t, srv.URL, "imeMode=zh&imeFuzzy=0")
	if code != 200 || v.ImeMode != "zh" || v.ImeFuzzy {
		t.Fatalf("update: code=%d imeMode=%q imeFuzzy=%v", code, v.ImeMode, v.ImeFuzzy)
	}
	conf = readConf()
	for _, want := range []string{"ime_mode=zh\n", "ime_fuzzy=0\n"} {
		if !strings.Contains("\n"+conf, "\n"+want) {
			t.Fatalf("settings.conf missing %q:\n%s", want, conf)
		}
	}

	// With imeFuzzy=0, omitting fuzzy query param must default to false.
	var r pinyin.QueryResult
	imeGetJSON(t, srv.URL, "/v1/enginex/ime/candidates?q=lanjing&correct=0", 200, &r)
	for _, c := range r.Candidates {
		if c.Text == "南京" {
			t.Fatalf("ime_fuzzy=0 default still returned fuzzy candidate 南京: %+v", r.Candidates)
		}
	}

	// Reload on fresh Server preserves ime_mode & ime_fuzzy.
	s2 := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir}, nil)
	defer s2.Close()
	s2.uiMu.Lock()
	loaded := s2.loadUI()
	s2.uiMu.Unlock()
	if loaded.ImeMode != "zh" || loaded.ImeFuzzy {
		t.Fatalf("reloaded: imeMode=%q imeFuzzy=%v", loaded.ImeMode, loaded.ImeFuzzy)
	}

	// Invalid values rejected with 400.
	for _, bad := range []string{"imeMode=jp", "imeMode=", "imeFuzzy=maybe"} {
		if badCode, _ := uiPost(t, srv.URL, bad); badCode != 400 {
			t.Errorf("uiPost(%q) = %d, want 400", bad, badCode)
		}
	}

	// Resetting to defaults removes keys from settings.conf.
	code, v = uiPost(t, srv.URL, "imeMode=native&imeFuzzy=1")
	if code != 200 || v.ImeMode != "native" || !v.ImeFuzzy {
		t.Fatalf("reset: code=%d imeMode=%q imeFuzzy=%v", code, v.ImeMode, v.ImeFuzzy)
	}
	conf = readConf()
	for _, key := range []string{"ime_mode=", "ime_fuzzy="} {
		if strings.Contains("\n"+conf, "\n"+key) {
			t.Fatalf("reset settings.conf still wrote %s:\n%s", key, conf)
		}
	}

	// Pin the IME controls and the translation keys checked by TestConsoleIsFullyTranslated.
	pageBytes, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(pageBytes)
	for _, want := range []string{
		`data-seg="imeMode"`,
		`data-v="native"`,
		`data-v="zh"`,
		`data-toggle="imeFuzzy"`,
		`data-i18n="tImeMode"`,
		`data-i18n="sImeMode"`,
		`data-i18n="imeModeNative"`,
		`data-i18n="imeModeZh"`,
		`data-i18n="tImeFuzzy"`,
		`data-i18n="sImeFuzzy"`,
		`imeMode:v.imeMode||'native'`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}
