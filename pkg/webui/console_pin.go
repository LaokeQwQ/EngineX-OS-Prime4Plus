package webui

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	consolePINFile   = "console-pin.json"
	consolePINLeast  = 4
	consolePINMost   = 12
	consolePINWrong  = 10    // wrong PINs, from wherever they came, before it rests
	consolePINRounds = 10000 // about 30 ms on a unit: the lock is what guards four digits, not this
)

var errConsolePINRests = errors.New("the PIN rests after too many wrong tries: sign in with the access code once")

// consolePIN is a PIN of the owner's own, typed on the sign-in page instead of the access code (#470). It opens that page
// only: other units, the relay and the tunnel go on using the access code. The code on the unit's screen is the way back, too.
// After ten wrong PINs the PIN rests until the code has been typed once, as the PIN of a SIM card does, so that nobody
// tries out four digits through a public link. A salted hash of it is kept in the state directory, which a factory reset empties.
type consolePIN struct {
	mu     sync.Mutex
	loaded bool
	saved  consolePINSaved
	wrong  map[string]int // by the network they came from: the right PIN from there takes back its own only
}

type consolePINSaved struct {
	Salt  []byte `json:"salt"`
	Hash  []byte `json:"hash"`
	Rests bool   `json:"rests,omitempty"`
}

func consolePINLike(s string) bool {
	return len(s) >= consolePINLeast && len(s) <= consolePINMost && strings.Trim(s, "0123456789") == ""
}

func (p *consolePIN) hash(pin string) []byte {
	h, err := pbkdf2.Key(sha256.New, pin, p.saved.Salt, consolePINRounds, sha256.Size)
	if err != nil {
		return nil
	}
	return h
}

func (p *consolePIN) loadLocked(dir string) {
	if p.loaded {
		return
	}
	p.loaded, p.wrong = true, map[string]int{}
	b, err := os.ReadFile(filepath.Join(dir, consolePINFile))
	if dir == "" || err != nil {
		return
	}
	var v consolePINSaved
	if json.Unmarshal(b, &v) == nil && len(v.Salt) >= 16 && len(v.Hash) == sha256.Size {
		p.saved = v
	}
}

func (p *consolePIN) saveLocked(dir string) error {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, consolePINFile)
	if len(p.saved.Hash) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(p.saved)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".console-pin-*") // 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// set keeps a new PIN; an empty one takes it away.
func (p *consolePIN) set(dir, pin string) error {
	if pin != "" && !consolePINLike(pin) {
		return errors.New("the PIN needs 4 to 12 digits")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(dir)
	old := p.saved
	p.saved = consolePINSaved{}
	if pin != "" {
		p.saved.Salt = make([]byte, 16)
		if _, err := rand.Read(p.saved.Salt); err != nil {
			p.saved = old
			return err
		}
		p.saved.Hash = p.hash(pin)
	}
	if err := p.saveLocked(dir); err != nil {
		p.saved = old
		return err
	}
	clear(p.wrong)
	return nil
}

func (p *consolePIN) state(dir string) (set, rests bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(dir)
	return len(p.saved.Hash) != 0, p.saved.Rests
}

// try checks a PIN that came from the network from.
func (p *consolePIN) try(dir, from, pin string) bool {
	if !consolePINLike(pin) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(dir)
	if len(p.saved.Hash) == 0 || p.saved.Rests {
		return false
	}
	if subtle.ConstantTimeCompare(p.hash(pin), p.saved.Hash) == 1 {
		delete(p.wrong, from)
		return true
	}
	p.wrong[from]++
	all := 0
	for _, n := range p.wrong {
		all += n
	}
	if all >= consolePINWrong {
		p.saved.Rests = true
		clear(p.wrong)
		_ = p.saveLocked(dir) // in memory it rests in any case
	}
	return false
}

// wake ends the rest: somebody typed the access code, which stands on the unit's screen.
func (p *consolePIN) wake(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadLocked(dir)
	clear(p.wrong)
	if p.saved.Rests {
		p.saved.Rests = false
		_ = p.saveLocked(dir)
	}
}

// trySignIn checks what was typed on the sign-in page: the access code, or the owner's PIN.
func (s *Server) trySignIn(r *http.Request, typed string) (ok, locked bool) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return false, false
	}
	return s.tryAuthCheck(r, func() bool {
		if s.isAccessCode(typed) {
			s.pin.wake(s.cfg.StateDir)
			return true
		}
		return s.pin.try(s.cfg.StateDir, authKey(r), typed)
	})
}

// handleSignIn is the console's card about signing in: whether there is a PIN, and how many browsers are signed in.
func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var v struct {
			PIN           *string `json:"pin"`
			SignOutOthers bool    `json:"signOutOthers"`
		}
		if !input(w, r, &v) {
			return
		}
		if v.PIN != nil {
			if err := s.pin.set(s.cfg.StateDir, *v.PIN); err != nil {
				fail(w, http.StatusBadRequest, err)
				return
			}
		}
		if v.SignOutOthers {
			mine, _, _ := s.consoleCookie(r)
			s.consoles.keepOnly(s.cfg.StateDir, mine)
		}
	}
	if r.URL.Query().Has("page") && s.minuteSince(&s.signInBack) { // the sign-in page asks (see consoleLoginScript)
		log.Print("console: that browser was signed in: it keeps this back for a page that is opened from a QR code or another app, and went straight on")
	}
	set, rests := s.pin.state(s.cfg.StateDir)
	respond(w, map[string]any{"pin": set, "rests": rests, "browsers": s.consoles.count(s.cfg.StateDir)})
}
