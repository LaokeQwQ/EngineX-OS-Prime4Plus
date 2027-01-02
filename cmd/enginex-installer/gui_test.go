package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testGUIApp() *guiApp {
	return &guiApp{base: &options{}, state: guiState{State: "idle"}, prompt: map[string]chan string{}, clients: map[chan []byte]struct{}{}, session: "session-token", csrf: "csrf-token", shutdown: make(chan struct{})}
}

func TestGUIRequiresTokenAndCookie(t *testing.T) {
	a := testGUIApp()
	h := http.HandlerFunc(a.handler)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodGet, "/?token=bad", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodGet, "/?token=session-token", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusFound {
		t.Fatalf("got %d", w.Code)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie security flags missing")
	}
}
func TestGUIRejectsCSRFAndCrossOrigin(t *testing.T) {
	a := testGUIApp()
	h := http.HandlerFunc(a.handler)
	r := httptest.NewRequest(http.MethodPost, "/api/detect", strings.NewReader("{}"))
	r.Header.Set("X-EngineX-Token", a.session)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("csrf got %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/api/detect", strings.NewReader("{}"))
	r.Header.Set("X-EngineX-Token", a.session)
	r.Header.Set("X-EngineX-CSRF", a.csrf)
	r.Header.Set("Origin", "http://127.0.0.1.evil.com")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("origin got %d", w.Code)
	}
}
func TestShouldStartGUI(t *testing.T) {
	o := &options{}
	o.GUI = true
	if !shouldStartGUI(o, 1, 0) {
		t.Fatal("explicit gui")
	}
	o.GUI = false
	o.CLI = true
	if shouldStartGUI(o, 0, 0) {
		t.Fatal("cli override")
	}
}
