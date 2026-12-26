package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQRPagesDefaultToEnglishAndRespectAcceptLanguage(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	tok := "beatporttokeni18n01"

	for _, tc := range []struct {
		name      string
		accept    string
		queryLang string
		wantLang  string
		wantText  string
	}{
		{name: "no header defaults to English", wantLang: `lang="en"`, wantText: "Connect Beatport"},
		{name: "Spanish falls back to English", accept: "es-ES,es;q=0.9,en;q=0.8", wantLang: `lang="en"`, wantText: "Connect Beatport"},
		{name: "en-US before zh-CN picks English", accept: "en-US,en;q=0.9,zh-CN;q=0.8", wantLang: `lang="en"`, wantText: "Connect Beatport"},
		{name: "zh-CN picks Simplified Chinese", accept: "zh-CN,zh;q=0.9", wantLang: `lang="zh-CN"`, wantText: "连接 Beatport"},
		{name: "zh-TW picks Traditional Chinese", accept: "zh-TW,zh;q=0.9", wantLang: `lang="zh-TW"`, wantText: "連接 Beatport"},
		{name: "query lang overrides header", accept: "zh-CN", queryLang: "en", wantLang: `lang="en"`, wantText: "Connect Beatport"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := "/m/beatport?t=" + tok
			if tc.queryLang != "" {
				url += "&lang=" + tc.queryLang
			}
			req := httptest.NewRequest(http.MethodGet, url, nil)
			if tc.accept != "" {
				req.Header.Set("Accept-Language", tc.accept)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			body := w.Body.String()
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, body)
			}
			if !strings.Contains(body, tc.wantLang) {
				t.Fatalf("expected %s in body", tc.wantLang)
			}
			if !strings.Contains(body, tc.wantText) {
				t.Fatalf("expected %q in body", tc.wantText)
			}
			if !strings.Contains(body, "EngineX OS") {
				t.Fatalf("expected EngineX OS branding in body")
			}
			if tc.wantLang == `lang="en"` && strings.Contains(body, "连接") {
				t.Fatalf("unexpected Chinese text in English page")
			}
		})
	}
}

func TestRequestLangRejectsMalformedQualityAndTags(t *testing.T) {
	cases := []struct {
		hdr  string
		want string
	}{
		{"zh-CN;q=oops,en;q=0.9", langEN},
		{"zh-CN;q=NaN,en;q=0.8", langEN},
		{"zh-CN;q=1.5,en;q=0.8", langEN},
		{"zh-CN;q=-0.1,en;q=0.8", langEN},
		{"zh-,en;q=0.5", langEN},
		{"zh-CN;q=0.8,zh-TW;q=0.9", langZHTW},
		{"zh-Hant-HK,en;q=0.5", langZHTW},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Language", tc.hdr)
		if got := requestLang(req); got != tc.want {
			t.Errorf("Accept-Language=%q: got %q, want %q", tc.hdr, got, tc.want)
		}
	}
	if _, ok := normalizeLangTag("zh-"); ok {
		t.Fatal("expected zh- to be rejected")
	}
	if _, ok := normalizeLangTag("zh-xx"); ok {
		t.Fatal("expected unsupported zh-xx to be rejected")
	}
}
