package webui

// The pre-checks in front of the redaction and event patterns (#451 follow-up) skip a pattern only
// when it cannot match: with them on, every message comes out exactly as with every pattern run.

import (
	"bufio"
	"encoding/json"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// Pieces that touch every pattern: credential words in several spellings and cases, separators that
// make or break a match, URLs, queries, encodings, mail addresses, provider token prefixes, Basic
// credentials, the console code, and the non-ASCII letters Go's case folding maps onto ASCII ones.
var redactPieces = []string{
	"token", "TOKEN", "Token", "access_token", "refreshToken", "x-token", "tokenizer", "password", "PassWord", "passwd",
	"passphrase", "pwd", "cookie", "Set-Cookie", "authorization", "Authorization", "credential", "signature", "jwt",
	"secret", "client_secret", "api key", "api-key", "API_KEY", "apikey", "rapid", "access code", "access-code",
	"accessing", "psk", "email", "E-Mail", "arl", "deezer_arl", "deezerArl", "early", "regularly", "music_u",
	"MUSIC_U", "session", "session_id", "sessionId", "SID", "sid", "inside", "bearer", "Bearer", "BEARER",
	"device code", "user_code", "authcode", "code verifier", "code_verifier", "decode", "codec", "pin", "PIN",
	"console pin", "ping", "mapping", "xoxb-", "xoxp-1", "xapp-1", "ghp_", "gho_x", "github_pat_11", "high", "basic",
	"Basic", "dXNlcjpwYXNz", "YWJj", "a@b.co", "dj@example.org", "%41", "%2F", "100%", "%zz", "http://h/p?q=1#f",
	"https://user:pw@host:8443/a/b?x=y", "//cdn/x", "/api/v1?x=1", "/path#frag", "?a=b&c=d", "&k=v", "file.txt",
	"=", ":", ": ", "= ", "\"", "'", "\\/", "/", "?", "#", "&", " ", "  ", "\t", "-", "_", "0x7f00", "12345", "(3/1381)",
	"[W] ", "[ ] ", "[EMain          ]", "[air.planck.jobcontroller]", "K", "ſ", "é", "中", "toKen", "paſſword",
	"seſſion", "console-code", "CONSOLE-CODE", "console code",
}

func randomMessage(r *rand.Rand) string {
	var b strings.Builder
	if r.Intn(4) == 0 {
		b.WriteString([]string{"[W] ", "[ ] ", "[I] ", "[C] ", " ", "\t", "engine-ui-hook: "}[r.Intn(7)])
	}
	for n := 1 + r.Intn(9); n > 0; n-- {
		b.WriteString(redactPieces[r.Intn(len(redactPieces))])
		if r.Intn(3) > 0 {
			b.WriteString([]string{" ", "=", ": ", "/", "?", "&", "_", "-", "", "  "}[r.Intn(10)])
		}
	}
	return b.String()
}

func checkRedactGuard(t *testing.T, msg string) {
	t.Helper()
	for _, code := range []string{"", "console-code"} {
		if got, want := redactLogWith(msg, code, true), redactLogWith(msg, code, false); got != want {
			t.Fatalf("redaction with pre-checks differs for %q (code %q):\n got %q\nwant %q", msg, code, got, want)
		}
	}
	if logEngineEvent.MatchString(msg) && !logEngineEventMaybe(msg) {
		t.Fatalf("the event pre-check rejects an event: %q", msg)
	}
}

func TestRedactionPreChecksChangeNothing_451(t *testing.T) {
	r := rand.New(rand.NewSource(451))
	for _, p := range redactPieces {
		checkRedactGuard(t, p)
	}
	for i := 0; i < 25000; i++ {
		checkRedactGuard(t, randomMessage(r))
	}
	// Every event pattern, as Engine and the guard write them.
	for _, msg := range []string{"Setting up prerequisites", "Starting application ...", "engine-ui-hook: Engine 5.4.0",
		"engine-ui-hook: x failed", "engine-ui-guard: Engine exited with signal 11", "[C] x", "[E] x", "[F] x",
		"[W] Tidal: handleErrors: ... Triggering logout.", "[W] x EventError", "[W] Timeout", "[W] a refused b",
		"[W] EngineX load step=carrier", "[ ] EngineX stems ready", "OfflineAnalyzer (3): Analyzed x", "logged in provider",
		"onLoginSucceeded", "autoConnectProvider", "Segmentation fault", "Aborted", "terminate called", "core dumped",
		"SIGSEGV", "SIGKILL", "Could not queue DRM page flip", "boot-activate: x", "x EngineX OS stays off this boot"} {
		if !logEngineEvent.MatchString(msg) {
			t.Fatalf("not an event for the pattern itself: %q", msg)
		}
		checkRedactGuard(t, msg)
	}
}

// The same on a real deck journal (ENGINEX_LOG_FIXTURE: journalctl's JSON of a copy's read, as
// tools/az01-packer/log-copy-sandbox.sh keeps it): every message, guard on and off.
func TestRedactionPreChecksChangeNothingOnARealJournal_451(t *testing.T) {
	fixture := os.Getenv("ENGINEX_LOG_FIXTURE")
	if fixture == "" {
		t.Skip("ENGINEX_LOG_FIXTURE not set")
	}
	f, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n, redacted, events := 0, 0, 0
	for sc.Scan() {
		var e exportEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		var msg string
		if json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		checkRedactGuard(t, msg)
		c := compactLogSpaces(redactLog(msg, "console-code"))
		checkRedactGuard(t, c)
		if c != compactLogSpaces(msg) {
			redacted++
		}
		if logEngineEvent.MatchString(c) {
			events++
		}
		n++
	}
	t.Logf("%d real messages: the same with and without pre-checks (%d changed by the redaction, %d events)", n, redacted, events)
}
