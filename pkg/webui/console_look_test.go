package webui

import (
	"bytes"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// consolePages returns the console page and the sign-in page as a browser gets it.
func consolePages(t *testing.T) (console, signIn string) {
	t.Helper()
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "K7M9-P4X2", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<form id="login"`) {
		t.Fatalf("signed out: %d, want the sign-in page", w.Code)
	}
	return string(b), w.Body.String()
}

// The logo is one small file, there for the sign-in page too, where nobody has a console cookie yet.
func TestConsoleMarkIsPublicSquareAndSmall(t *testing.T) {
	s := New(Config{AccessToken: "K7M9-P4X2", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/icons/enginex", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "max-age=86400" {
		t.Fatalf("logo: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	if n := w.Body.Len(); n > 30_000 {
		t.Errorf("the logo has %d bytes, want 30 KB or less", n)
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil || c.Width != c.Height || c.Width < 256 {
		t.Errorf("logo %dx%d (%v), want a square of at least 256 pixels", c.Width, c.Height, err)
	}
	// Both the old and versioned URLs must serve the original monochrome mark,
	// not the previous gold icon. A blank file is not a valid replacement.
	logo, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	white, black := 0, 0
	for y := 0; y < c.Height; y++ {
		for x := 0; x < c.Width; x++ {
			r, g, b, _ := logo.At(x, y).RGBA()
			if r != g || g != b {
				t.Fatal("expected the white headphone logo")
			}
			if r > 0xe000 {
				white++
			} else if r < 0x2000 {
				black++
			}
		}
	}
	if white < c.Width*c.Height/10 || black < c.Width*c.Height/2 {
		t.Fatal("missing mark or backdrop")
	}
	fresh := httptest.NewRecorder()
	s.ServeHTTP(fresh, httptest.NewRequest("GET", "/icons/enginex?v=white1", nil))
	if fresh.Code != 200 || !bytes.Equal(w.Body.Bytes(), fresh.Body.Bytes()) {
		t.Fatal("console logo URLs disagree")
	}
	console, signIn := consolePages(t)
	for name, page := range map[string]string{"console": console, "sign-in page": signIn} {
		if !strings.Contains(page, `<img src="/icons/enginex?v=white1"`) || !strings.Contains(page, `<link rel="icon" href="/icons/enginex?v=white1">`) {
			t.Errorf("the %s does not show the logo", name)
		}
	}
}

// A deck is often on a network of its own: the pages ask no other address for anything. Links a person taps are fine.
func TestConsolePagesLoadNothingFromOutside(t *testing.T) {
	console, signIn := consolePages(t)
	for name, page := range map[string]string{"console": console, "sign-in page": signIn} {
		for _, bad := range []string{
			`(?i)<(?:script|img|iframe|video|audio|source|embed|object)[^>]*\s(?:src|srcset|data|poster)\s*=\s*["']?(?:https?:)?//`,
			`(?i)<link[^>]*href\s*=\s*["']?(?:https?:)?//`,
			`(?i)url\(\s*["']?(?:https?:)?//`,
			`(?i)@import`,
			`fetch\(\s*['"\x60](?:https?:)?//`,
			`\bimport\s*\(`,
		} {
			if m := regexp.MustCompile(bad).FindString(page); m != "" {
				t.Errorf("the %s loads something from outside: %q", name, m)
			}
		}
	}
}

// Both pages show the same letters. The licence of the typeface goes wherever its letters go.
func TestConsoleLettersComeWithTheirLicence(t *testing.T) {
	console, signIn := consolePages(t)
	face := regexp.MustCompile(`@font-face\{[^\n]*data:font/woff2;base64,[^\n]*\}`)
	line := face.FindString(console)
	if line == "" || face.FindString(signIn) != line || strings.Contains(signIn, "/*fontFace*/") {
		t.Fatal("the sign-in page does not carry the console's own letters")
	}
	if !strings.Contains(line, "Unbounded Project Authors") || !strings.Contains(line, "SIL Open Font License 1.1") {
		t.Error("the @font-face line does not name the authors and the licence")
	}
	for path, want := range map[string]string{"../../NOTICE": "third_party/unbounded/", "../../third_party/unbounded/OFL.txt": "SIL OPEN FONT LICENSE Version 1.1"} {
		if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s does not carry the licence: %v", path, err)
		}
	}
}

// Night is the first impression; day is a choice kept in the browser, set before the first paint on both pages.
func TestConsolePagesOpenAtNight(t *testing.T) {
	console, signIn := consolePages(t)
	for name, page := range map[string]string{"console": console, "sign-in page": signIn} {
		if !strings.Contains(page, `<html lang="en" data-light="night">`) {
			t.Errorf("the %s does not open at night", name)
		}
		early := strings.Index(page, `<script id="early">`)
		if early < 0 || early > strings.Index(page, "<style>") || !strings.Contains(page[early:early+300], "enginex-console-light") {
			t.Errorf("the %s paints before it knows the chosen light", name)
		}
	}
}

// The page asks in a sheet of its own, which answers later. A question that is not awaited is a promise, and a
// promise counts as yes: it would restart the deck, delete Stems or uninstall without an answer.
func TestConsoleQuestionsAreAwaited(t *testing.T) {
	console, _ := consolePages(t)
	n := 0
	for _, m := range regexp.MustCompile(`.{0,24}\bconfirm\(`).FindAllString(console, -1) {
		if strings.HasSuffix(m, "window.confirm(") {
			continue
		}
		if n++; !strings.HasSuffix(m, "await confirm(") {
			t.Errorf("a question nobody waits for: %q", m)
		}
	}
	if n < 10 {
		t.Errorf("only %d questions found, the page asks more", n)
	}
}
