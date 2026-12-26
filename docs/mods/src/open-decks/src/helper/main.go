// Command open-decks-helper keeps the Open Decks lineup on disk for the QML panel. It only stores
// state: the timer runs in QML, so it keeps counting if this helper is paused (Performance Mode).
//
//	open-decks-helper serve    run (start.sh starts it in the background)
//	open-decks-helper health   exit 0 once /state answers
//
// API on 127.0.0.1:17872 only: GET /state, PUT /state (JSON, validated, stored atomically, 0600).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	modID    = "open-decks"
	port     = 17872 // not used by EngineX or the official Mods
	maxBody  = 64 << 10
	maxDJs   = 100
	maxName  = 40 // runes
	maxMin   = 240
	maxMilli = 1e14 // ~year 5138: rejects garbage, allows any real timestamp
)

type DJ struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Min  int    `json:"min"`
}

// State is the whole lineup plus the timer, exactly as Store.qml serialises it.
type State struct {
	V          int     `json:"v"`
	DJs        []DJ    `json:"djs"`
	NextID     int     `json:"nextId"`
	DefaultMin int     `json:"defaultMin"`
	Current    int     `json:"current"`
	StartedAt  float64 `json:"startedAt"`
	PausedAt   float64 `json:"pausedAt"`
	PausedMs   float64 `json:"pausedMs"`
	ExtraSec   int     `json:"extraSec"`
	Finished   bool    `json:"finished"`
	// Screen-border alerts: on/off and the first (amber) warning in minutes; red is fixed at 1 min.
	BorderAlerts bool `json:"borderAlerts"`
	WarnMin      int  `json:"warnMin"`
}

func (s *State) validate() error {
	if s.V != 1 {
		return errors.New("unsupported version")
	}
	if len(s.DJs) > maxDJs {
		return fmt.Errorf("more than %d DJs", maxDJs)
	}
	seen := map[int]bool{}
	maxID := 0
	for i, d := range s.DJs {
		if d.ID < 1 || seen[d.ID] {
			return fmt.Errorf("DJ %d: bad or duplicate id", i+1)
		}
		seen[d.ID] = true
		maxID = max(maxID, d.ID)
		if d.Name != strings.TrimSpace(d.Name) || d.Name == "" || !utf8.ValidString(d.Name) || utf8.RuneCountInString(d.Name) > maxName {
			return fmt.Errorf("DJ %d: name must be 1-%d characters", i+1, maxName)
		}
		for _, r := range d.Name {
			if unicode.IsControl(r) {
				return fmt.Errorf("DJ %d: control character in name", i+1)
			}
		}
		if d.Min < 1 || d.Min > maxMin {
			return fmt.Errorf("DJ %d: minutes must be 1-%d", i+1, maxMin)
		}
	}
	switch {
	case s.NextID <= maxID:
		return errors.New("nextId must be above every id")
	case s.DefaultMin < 1 || s.DefaultMin > maxMin:
		return errors.New("bad default minutes")
	case s.Current < -1 || s.Current >= len(s.DJs):
		return errors.New("current out of range")
	case s.StartedAt < 0 || s.StartedAt > maxMilli || s.PausedAt < 0 || s.PausedAt > maxMilli || s.PausedMs < 0 || s.PausedMs > maxMilli:
		return errors.New("bad timer values")
	case s.ExtraSec < -maxMin*60 || s.ExtraSec > maxMin*60:
		return errors.New("bad extension")
	case s.WarnMin < 2 || s.WarnMin > 30:
		return errors.New("warnMin must be 2-30")
	}
	return nil
}

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		if err := serve(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "health":
		c := http.Client{Timeout: 300 * time.Millisecond}
		for range 20 {
			if r, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/state"); err == nil {
				r.Body.Close()
				if r.StatusCode == 200 {
					return
				}
			}
			time.Sleep(150 * time.Millisecond)
		}
		fmt.Fprintln(os.Stderr, "helper did not become ready")
		os.Exit(1)
	default:
		fmt.Fprintln(os.Stderr, "usage: open-decks-helper serve|health")
		os.Exit(2)
	}
}

func stateFile() string {
	base := os.Getenv("ENGINEX_MOD_STATE")
	if base == "" {
		base = "/data/enginex/mods-state"
	}
	return filepath.Join(base, modID, "lineup.json")
}

func serve() error {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: newHandler(stateFile(), port), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sig; srv.Close() }()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync() // a deck can lose power at any moment
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func newHandler(path string, port int) http.Handler {
	local := map[string]bool{"127.0.0.1:" + strconv.Itoa(port): true, "localhost:" + strconv.Itoa(port): true}
	reply := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	// Only the deck's own QML: no foreign Host (DNS rebinding) and no browser Origin (CSRF).
	guard := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if o := r.Header.Get("Origin"); !local[r.Host] || (o != "" && o != "null") {
				reply(w, 403, map[string]string{"error": "local QML only"})
				return
			}
			next(w, r)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", guard(func(w http.ResponseWriter, r *http.Request) {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			reply(w, 200, map[string]any{}) // first run: the panel uses its defaults
			return
		}
		if err != nil {
			reply(w, 500, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	}))
	mux.HandleFunc("PUT /state", guard(func(w http.ResponseWriter, r *http.Request) {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		dec.DisallowUnknownFields()
		var s State
		if err := dec.Decode(&s); err != nil {
			reply(w, 400, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}
		if s.DJs == nil {
			s.DJs = []DJ{}
		}
		if err := s.validate(); err != nil {
			reply(w, 400, map[string]string{"error": err.Error()})
			return
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		_ = enc.Encode(s)
		if err := writeAtomic(path, buf.Bytes()); err != nil {
			reply(w, 500, map[string]string{"error": err.Error()})
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	}))
	return mux
}
