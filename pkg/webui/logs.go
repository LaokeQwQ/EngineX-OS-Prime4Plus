package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Engine reads this stock Qt logging configuration at startup.
var verboseLogPath = "/data/logging.ini"

const verboseLogRules = "[Rules]\n*.debug=true\nqt.*.debug=false\n"

func writeVerboseLog(enabled bool) error {
	if !enabled {
		if err := os.Remove(verboseLogPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(verboseLogPath), ".logging-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(verboseLogRules); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(f.Name(), verboseLogPath)
}

const (
	// A download stays small enough for a phone (#451); logs_export.go decides what fills it.
	logDownloadLimit   = 3 << 20
	logReadLimit       = 4 << 20
	logTruncated       = "[Log truncated at export limit]\n"
	logDownloadTimeout = 25 * time.Second
	logSummaryReserve  = 8 << 10
)

var (
	// Drop the whole journal message, including multiline/escaped payloads, when
	// it carries a credential key-value/header or Bearer token. Non-secret prose
	// ("early", "token refresh failed", "session expired") is preserved.
	sensitiveLog = regexp.MustCompile(`(?i)(?:(?:[a-z0-9_-]*(?:token|password|passwd|passphrase|pwd|cookie|authorization|credential|signature|jwt|secret|api[ _-]?key|access[ _-]?code|psk|email)[a-z0-9_-]*|\b(?:[a-z0-9]+[_-])*(?:deezer)?arl(?:[_-][a-z0-9]+)*|\b(?:[a-z0-9]+[_-])*(?:music_u|session|sid)(?:[_-]?id)?)\b\\?["']?\s*[:=]\s*\S|\bbearer\s+\S+)`)
	// OAuth device grants and our relay header can carry secrets without a
	// "token" key. Match specific field names, not generic code= or state=:
	// those appear in ordinary error and Engine state diagnostics.
	authFieldLog = regexp.MustCompile(`(?i)\b(?:(?:device|user|auth(?:orization)?|pairing|x-enginex-deck)[ _-]?code|code[ _-]?verifier|(?:console[ _-]?)?pin)\b\\?["']?\s*[:=]\s*\S`)
	// Some libraries print an opaque credential without its field/header.
	// Classify by vendor prefix; do not depend on a particular token length.
	providerTokenLog = regexp.MustCompile(`(?i)\b(?:xox[abprs]-|xapp-|gh[pousr]_|github_pat_)[a-z0-9]`)
	basicLog         = regexp.MustCompile(`(?i:\bbasic)\s+([A-Za-z0-9+/]+={0,2})`)
	emailLog         = regexp.MustCompile(`(?i)\b[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}\b`)
	encodedLog       = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
	logQuery         = regexp.MustCompile(`([?&][a-zA-Z0-9_.%~-]+=)[^&\s<>"']*`)
	// Relative request targets can carry an opaque query (no key=value) or
	// just a fragment. Only retain field names for conventional query forms.
	logRelativeSuffix = regexp.MustCompile(`/[^\s<>"'?#]*[?#][^\s<>"']*`)
	logFormQuery      = regexp.MustCompile(`^(?:[a-zA-Z0-9_.%~-]+=[^&]*&)*[a-zA-Z0-9_.%~-]+=[^&]*$`)
	logURL            = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*:)?//[^\s<>"']+`)
)

// Unlike "Bearer", "Basic" occurs in non-secret diagnostic prose. A bare
// Basic credential encodes user:password; the header form is already handled
// by sensitiveLog regardless of encoding. Inputs are bounded by the exporters.
func hasBasicLogCredential(message string) bool {
	for {
		match := basicLog.FindStringSubmatchIndex(message)
		if match == nil {
			return false
		}
		raw := strings.TrimRight(message[match[2]:match[3]], "=")
		decoded, _ := base64.RawStdEncoding.DecodeString(raw)
		if bytes.IndexByte(decoded, ':') >= 0 {
			return true
		}
		message = message[match[1]:]
	}
}

func redactLog(message, accessCode string) string {
	return redactLogWith(message, accessCode, true)
}

// Literals at least one of which every match of a credential pattern holds (case-folded: the patterns
// are case-insensitive). A copy at deck speed spent two thirds of its CPU in these regexes on lines
// that hold none of them (#451).
var (
	logSensitiveWords = []string{"token", "password", "passwd", "passphrase", "pwd", "cookie", "authorization", "credential",
		"signature", "jwt", "secret", "api", "access", "psk", "email", "arl", "music_u", "session", "sid", "bearer"}
	logAuthFieldWords   = []string{"code", "pin"}
	logProviderPrefixes = []string{"xox", "xapp-", "gh", "github_pat_"}
	logBasicWord        = []string{"basic"}
)

// redactLogWith is redactLog; guard skips each pattern when the text lacks the literals every match of it
// holds, which gives the same result: the rules are the patterns. The case-folded words are looked for
// only in ASCII text, because Go's case folding also maps K (Kelvin) and ſ (long s) onto k and s;
// other text runs every pattern. The tests compare guard on and off.
func redactLogWith(message, accessCode string, guard bool) string {
	message = strings.ReplaceAll(message, `\/`, `/`)
	folded := guard && isASCIIText(message)
	lower := message
	if folded {
		lower = strings.ToLower(message)
	}
	words := func(ws []string) bool { return !folded || containsAnyOf(lower, ws) }
	chars := func(cs string) bool { return !guard || strings.ContainsAny(message, cs) }
	// Hide encoded messages in full: malformed or repeated escapes must not
	// bypass credential checks or turn encoded spaces into partial URL leaks.
	// stdout continuations can be separate journal entries, so hide indentation too.
	if words(logSensitiveWords) && sensitiveLog.MatchString(message) ||
		words(logAuthFieldWords) && chars(":=") && authFieldLog.MatchString(message) ||
		words(logProviderPrefixes) && providerTokenLog.MatchString(message) ||
		words(logBasicWord) && hasBasicLogCredential(message) ||
		chars("@") && emailLog.MatchString(message) || chars("%") && encodedLog.MatchString(message) ||
		strings.HasPrefix(message, " ") || strings.HasPrefix(message, "\t") ||
		accessCode != "" && bootCodeText(accessCode) != "" && strings.Contains(bootCodeText(message), bootCodeText(accessCode)) {
		return "[REDACTED: credential-related message]"
	}
	if guard && !strings.Contains(message, "//") && !(strings.Contains(message, "/") && strings.ContainsAny(message, "?#")) &&
		!(strings.ContainsAny(message, "?&") && strings.Contains(message, "=")) {
		return message // no URL, no request target with a query or fragment, no query field
	}
	message = logURL.ReplaceAllStringFunc(message, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return "[REDACTED URL]"
		}
		if u.User != nil {
			u.User = url.User("REDACTED")
		}
		if u.RawQuery != "" || u.ForceQuery {
			u.RawQuery = "REDACTED"
			u.ForceQuery = false
		}
		if u.Fragment != "" {
			u.Fragment = "REDACTED"
		}
		return u.String()
	})
	message = logRelativeSuffix.ReplaceAllStringFunc(message, func(raw string) string {
		target, _, fragment := strings.Cut(raw, "#")
		if path, query, found := strings.Cut(target, "?"); found && query != "" && !logFormQuery.MatchString(query) {
			target = path + "?REDACTED"
		}
		if fragment {
			target += "#REDACTED"
		}
		return target
	})
	return logQuery.ReplaceAllString(message, "${1}REDACTED")
}

func isASCIIText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Units in a log download. The storage units come first, with their own
// share of the size limit: a verbose Engine log used to fill the whole
// download, so the rekordbox conversion and mount messages were missing (#182).
// rb-bridge runs from the edisksd hook at mount time, so its messages are
// logged under edisksd.service.
var (
	logEngineUnits  = []string{"engine.service", "stream-sync.service", "enginex-stream-sync.service"}
	logStorageUnits = []string{"edisksd.service", "rb-bridge.service", "enginex-rb-bridge.service", "enginex-storage@*.service"}
)

const (
	logStorageLimit = 512 << 10
	logStorageLines = "--lines=2000"
)

func logUnitAllowed(units []string, unit string) bool {
	for _, u := range units {
		if u == unit || strings.HasSuffix(u, "@*.service") && strings.HasPrefix(unit, strings.TrimSuffix(u, "*.service")) && strings.HasSuffix(unit, ".service") {
			return true
		}
	}
	return false
}

// Read bounded JSON journal entries without exporting fragments of a MESSAGE.
// Only the resulting redacted plain text reaches the browser.
func journalText(src io.Reader, accessCode string) ([]byte, bool, error) {
	return journalUnitsText(src, accessCode, logEngineUnits, logDownloadLimit)
}

func journalUnitsText(src io.Reader, accessCode string, units []string, limit int) ([]byte, bool, error) {
	input := &io.LimitedReader{R: src, N: logReadLimit}
	dec := json.NewDecoder(input)
	var out bytes.Buffer
	for {
		var entry struct {
			Message   json.RawMessage `json:"MESSAGE"`
			Unit      string          `json:"_SYSTEMD_UNIT"`
			Timestamp string          `json:"__REALTIME_TIMESTAMP"`
		}
		err := dec.Decode(&entry)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) && input.N == 0 {
			return out.Bytes(), input.N == 0, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !logUnitAllowed(units, entry.Unit) {
			continue
		}
		var message string
		if json.Unmarshal(entry.Message, &message) != nil {
			continue
		} // binary entries
		us, err := strconv.ParseInt(entry.Timestamp, 10, 64)
		if err != nil {
			continue
		}
		line := fmt.Sprintf("%s %s: %s\n", time.UnixMicro(us).UTC().Format(time.RFC3339Nano), entry.Unit, redactLog(message, accessCode))
		if out.Len()+len(line) > limit-len(logTruncated) {
			return out.Bytes(), true, nil
		}
		out.WriteString(line)
	}
}

func (s *Server) downloadLogs(w http.ResponseWriter, r *http.Request) {
	if !s.logsMu.TryLock() {
		fail(w, http.StatusTooManyRequests, errors.New("log download already in progress"))
		return
	}
	defer s.logsMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), logDownloadTimeout)
	defer cancel()
	header := []byte(formatAudioXrunsHeader(readAudioXruns()))
	storageLimit := logStorageLimit
	if rem := logDownloadLimit - len(header); storageLimit > rem {
		storageLimit = rem
	}
	storage, storageLimited, err := readJournal(ctx, s.cfg.AccessToken, logStorageUnits, logStorageLines, storageLimit)
	if err != nil {
		fail(w, 500, errors.New("could not read logs"))
		return
	}
	if storageLimited && len(storage) > 0 {
		storage = append(storage, logTruncated...)
	}
	// The boot before this one, from the copy stream-sync saved (the journal is in RAM).
	var previous []byte
	if prev, saved := s.previousBootLog(); len(prev) > 0 {
		if len(prev) > logPreviousLimit {
			prev = prev[:logPreviousLimit]
			if i := bytes.LastIndexByte(prev, '\n'); i >= 0 {
				prev = prev[:i+1]
			}
		}
		previous = append([]byte("== Previous boot (saved "+orNone(saved)+"; newest first) ==\n"), prev...)
	}
	// The moments before the newest unexpected Engine stop, saved apart within a second (#451).
	var crash []byte
	if text, label := s.lastCrashLog(); len(text) > 0 {
		crash = append([]byte("== Last crash ("+label+"; newest first) ==\n"), cutAtLine(text, logCrashLimit)...)
	}
	recentLimit := logDownloadLimit - len(header) - logSummaryReserve - logEventsLimit - len(storage) - len(previous) - len(crash) - len(logTruncated)
	x := newLogExport(s.cfg.AccessToken, logEventsLimit, max(recentLimit, 0))
	if err := x.collect(ctx, logEngineLines, logEngineReadLimit); err != nil {
		fail(w, 500, errors.New("could not read logs"))
		return
	}
	out := make([]byte, 0, logDownloadLimit)
	out = append(out, header...)
	out = append(out, x.summary(s.logAbout(), currentBootID())...)
	out = append(out, "== Events this boot (Engine starts and exits, errors, sign-in, Stems, analysis; newest first) ==\n"...)
	out = append(out, x.events.bytes()...)
	out = append(out, crash...)
	out = append(out, previous...)
	if len(storage) > 0 {
		out = append(out, "== Storage (newest first) ==\n"...)
		out = append(out, storage...)
	}
	out = append(out, "== Recent log (newest first) ==\n"...)
	out = append(out, x.recent.bytes()...)
	if x.limited || x.recent.dropped > 0 || len(x.collapsed) > 0 {
		out = append(out, logTruncated...)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="enginex-logs.txt"`)
	w.Write(out)
}

// readJournal exports the current boot's units, newest first, within limit bytes
// (without wall-clock --since/--until filters that drop pre-NTP boot logs).
func readJournal(ctx context.Context, accessCode string, units []string, lines string, limit int) ([]byte, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"--no-pager", "--quiet", "--all", "--reverse", "--boot", lines, "--output=json"}
	for _, u := range units {
		args = append(args, "--unit="+u)
	}
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	pipe, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, false, err
	}
	body, limited, readErr := journalUnitsText(pipe, accessCode, units, limit)
	// journalUnitsText stops at either byte limit; reap the producer in all cases.
	if limited || readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, false, readErr
	}
	if waitErr != nil && !limited {
		return nil, false, waitErr
	}
	return body, limited, nil
}
