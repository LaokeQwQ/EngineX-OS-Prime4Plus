package webui

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"strings"
)

// A login Engine got without the gateway (#513). Engine gets one from the Engine DJ profile, which hands it an access token and never a
// refresh grant, or from TIDAL itself while the stock Engine runs first on a second-generation deck. It is newer than the stored one,
// but Engine also keeps sending the token it held before the gateway renewed the login (#336 S10). The two are told apart by a history
// of every token this deck stored or was shown: a token that is not in it comes from a newer login.

// maxLoginSeen bounds the history; a login adds two entries.
const maxLoginSeen = 64

// tidalTakeover is a refresh grant of Engine's that is newer than the stored grant over.
type tidalTakeover struct{ grant, over string }

// seenPath is the history: one SHA-256 digest per line, oldest first.
func (g *tidalGateway) seenPath() string {
	if g.s == nil || g.s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(g.s.cfg.StateDir, "tidal-login-seen")
}

// loginSeenLocked is the history. One that cannot be read counts as none. Caller holds authMu.
func (g *tidalGateway) loginSeenLocked() []string {
	if !g.loginSeenLoaded {
		g.loginSeen, _ = readGrantList(g.seenPath())
		g.loginSeenLoaded = true
	}
	return g.loginSeen
}

// noteLoginLocked adds the tokens of logins to the history. Caller holds authMu.
func (g *tidalGateway) noteLoginLocked(logins ...tidalAuth) {
	seen, n := g.loginSeenLocked(), 0
	for _, a := range logins {
		for _, tok := range []string{a.AccessToken, a.RefreshToken} {
			if d := refreshGrantDigest(tok); d != "" && !grantListHas(seen, d) {
				seen, n = append(seen, d), n+1
			}
		}
	}
	if n == 0 {
		return
	}
	g.loginSeen = seen[max(0, len(seen)-maxLoginSeen):]
	if p := g.seenPath(); p != "" {
		if _, err := writeGrantList(p, g.loginSeen, nil); err != nil {
			log.Print("stream-sync: could not save which TIDAL logins this deck has seen")
		}
	}
}

func (g *tidalGateway) noteEngineToken(tok string) {
	g.authMu.Lock()
	defer g.authMu.Unlock()
	g.noteLoginLocked(tidalAuth{AccessToken: tok})
}

// takeoverPath holds the grant of Engine's that last went out as a takeover, and the stored grant it was to replace: two digests.
func (g *tidalGateway) takeoverPath() string {
	if g.s == nil || g.s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(g.s.cfg.StateDir, "tidal-takeover")
}

// noteTakeover remembers, over a restart too, that Engine's grant goes out in place of over. Without it a grant in doubt is
// not asked with again, so a failure to write costs only the retry.
func (g *tidalGateway) noteTakeover(grant, over string) {
	g.authMu.Lock()
	defer g.authMu.Unlock()
	if _, err := writeGrantList(g.takeoverPath(), []string{refreshGrantDigest(grant), refreshGrantDigest(over)}, nil); err != nil {
		log.Print("stream-sync: could not remember which TIDAL login is being taken over")
	}
}

// takeoverInDoubtLocked reports whether the grant d, whose answer is missing, went out as a takeover of the login that is still
// stored, and TIDAL has not refused or replaced it. Caller holds authMu.
func (g *tidalGateway) takeoverInDoubtLocked(d string) bool {
	spent := false
	if err := scanGrantList(g.spentPath(), func(x string) { spent = spent || x == d }); err != nil || spent {
		return false
	}
	sent, err := readGrantList(g.takeoverPath())
	if err != nil || len(sent) != 2 || sent[0] != d {
		return false
	}
	a, state := g.readAuthState()
	return state == authStoreLoaded && sent[1] == refreshGrantDigest(a.RefreshToken)
}

// newerFromEngine reports whether tok, which Engine sent, belongs to a login newer than the stored one.
func (g *tidalGateway) newerFromEngine(tok string, grant bool) bool {
	g.authMu.Lock()
	defer g.authMu.Unlock()
	return g.newerFromEngineLocked(tok, grant)
}

func (g *tidalGateway) newerFromEngineLocked(tok string, grant bool) bool {
	d, seen := refreshGrantDigest(tok), g.loginSeenLocked()
	if d == "" || grantListHas(seen, d) {
		return false
	}
	// A grant in doubt is not sent. One exception: Engine's grant that went out as a takeover and got no answer (TIDAL was busy) is
	// still the newer login. mayAskWith paces when it goes out again, and the used-up stored one must not go in its place.
	if never, err := g.neverSendLocked(tok); err != nil || never && !(grant && g.takeoverInDoubtLocked(d)) {
		return false
	}
	if len(seen) == 0 && !grant {
		// Nothing is known about the login an earlier version stored: it stays as long as it can renew itself. (The used-up grants of
		// that version are on the spent list, so a grant needs no history.)
		if a, _ := g.readAuthState(); !isSyntheticTidalToken(a.RefreshToken) {
			if never, err := g.neverSendLocked(a.RefreshToken); !never && err == nil {
				g.noteLoginLocked(a, tidalAuth{AccessToken: tok})
				return false
			}
		}
	}
	return true
}

// takeEngineLogin stores the login of access, a token TIDAL has just accepted, when it is newer than the stored one. Nothing of the
// older login stays, or its grant would later answer for another account, except when TIDAL's tokens name the same user: then the
// grant keeps renewing the login without Engine (#336 S10).
func (g *tidalGateway) takeEngineLogin(access string) {
	g.authMu.Lock()
	defer g.authMu.Unlock()
	a, state := g.readAuthState()
	if state == authStoreMissing && g.refusedLogin != "" && !isSyntheticTidalToken(access) {
		// The login before it was refused and dropped while this token was on its way: it is the DJ's login now, or the refused one after
		// all, when TIDAL takes it again. (After a sign-out by hand nothing is taken in.)
		if err := g.replaceRealAuthLocked(tidalAuth{AccessToken: access}, func(gen authGeneration) bool { return gen.state == authStoreMissing }); err == nil {
			log.Print("stream-sync: a new TIDAL login from Engine took the place of the refused one")
		}
		return
	}
	if state != authStoreLoaded || a.AccessToken == access || isSyntheticTidalToken(a.AccessToken) || !g.newerFromEngineLocked(access, false) {
		return
	}
	next := tidalAuth{AccessToken: access}
	if user := tidalTokenUser(access); user != "" && user == tidalTokenUser(a.AccessToken) {
		next = a
		next.AccessToken = access
		if never, err := g.neverSendLocked(a.RefreshToken); never || err != nil {
			next.RefreshToken = ""
		}
	}
	err := g.replaceRealAuthLocked(next, func(gen authGeneration) bool {
		return gen.state == authStoreLoaded && gen.auth.AccessToken == a.AccessToken && gen.auth.RefreshToken == a.RefreshToken
	})
	switch {
	case err == nil:
		log.Print("stream-sync: a newer TIDAL login from Engine replaced the stored one")
	case !errors.Is(err, errTidalGrantNotCurrent):
		log.Print("stream-sync: could not store the newer TIDAL login from Engine")
	}
}

// tidalTokenUser is the user a TIDAL access token names (the uid claim), "" when it does not say.
func tidalTokenUser(access string) string {
	part := strings.Split(access, ".")
	if len(part) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(part[1])
	if err != nil {
		return ""
	}
	var v struct {
		UID json.RawMessage `json:"uid"`
	}
	if json.Unmarshal(b, &v) != nil || string(v.UID) == "null" {
		return ""
	}
	return strings.Trim(string(v.UID), `"`)
}
