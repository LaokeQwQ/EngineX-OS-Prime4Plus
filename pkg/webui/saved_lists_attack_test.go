package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// scDeck is a deck and a SoundCloud with the profiles 7 and 8. Each has one public set, and
// a private one only its own login gets, through /me or beside its public profile.
type scDeck struct {
	t      *testing.T
	uiDir  string
	state  string
	api    *httptest.Server
	down   atomic.Bool
	during atomic.Pointer[func()] // runs once, while the first page of a profile is asked for
}

func newSCDeck(t *testing.T) *scDeck {
	d := &scDeck{t: t, uiDir: t.TempDir(), state: t.TempDir()}
	if err := os.WriteFile(filepath.Join(d.uiDir, "settings.conf"), []byte("scope=soundcloud\nlang=en\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.down.Load() {
			w.WriteHeader(503)
			return
		}
		login := strings.TrimPrefix(r.Header.Get("Authorization"), "OAuth login-")
		who, page := "", r.URL.Query().Get("page")
		switch {
		case r.URL.Path == "/token":
			io.WriteString(w, `{"access_token":"app","expires_in":3600}`)
			return
		case strings.Contains(r.URL.Path, "/likes/"):
			io.WriteString(w, `{"collection":[]}`)
			return
		case r.URL.Path == "/me/playlists":
			who = login
		case strings.HasPrefix(r.URL.Path, "/users/") && strings.HasSuffix(r.URL.Path, "/playlists"):
			who = strings.Split(r.URL.Path, "/")[2]
			if f := d.during.Swap(nil); f != nil && page == "" {
				(*f)()
			}
		default:
			io.WriteString(w, `{"collection":[]}`)
			return
		}
		if page == "" {
			io.WriteString(w, `{"collection":[{"id":`+who+`1,"title":"Public `+who+`"}],"next_href":"`+d.api.URL+r.URL.Path+`?page=2"}`)
			return
		}
		if login == who {
			io.WriteString(w, `{"collection":[{"id":`+who+`2,"title":"PRIVATE `+who+`"}]}`)
			return
		}
		io.WriteString(w, `{"collection":[]}`)
	}))
	t.Cleanup(d.api.Close)
	d.profile(0)
	return d
}

// profile is what the deck saves when somebody types the profile (0: nobody did).
func (d *scDeck) profile(id int64) {
	d.t.Helper()
	if err := providers.SaveJSON(filepath.Join(d.state, "soundcloud-owner.json"), soundCloudOwner{UserID: id, ClientID: "app", Secret: "s"}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *scDeck) start() *Server {
	return New(Config{UIDir: d.uiDir, StateDir: d.state, SoundCloudURL: d.api.URL, SoundCloudTokenURL: d.api.URL + "/token"}, nil)
}

func (d *scDeck) signIn(s *Server, id int64, who string) {
	d.t.Helper()
	v, err := s.ownerSession("soundcloud")
	if err == nil {
		err = s.linkSoundCloudAccount(v, id, "dj"+who, "login-"+who, "refresh-"+who, time.Now().Add(time.Hour))
	}
	if err != nil {
		d.t.Fatal(err)
	}
	s.mu.Lock()
	v.Ready = true // as the login page does
	s.mu.Unlock()
}

func (d *scDeck) shows(s *Server) string {
	d.t.Helper()
	return joinTitles(shownLists(d.t, s, "/v1/users/1/playlists?limit=50"))
}

// afterRestart is what the deck shows when it is switched on while SoundCloud is away.
func (d *scDeck) afterRestart() string {
	d.t.Helper()
	d.down.Store(true)
	defer d.down.Store(false)
	s := d.start()
	defer s.Close()
	return d.shows(s)
}

const scLiked = "Liked Tracks & Sets"

// One deck, one evening: a guest's profile, the DJ's login, signed out, the same profile
// typed by a guest, another DJ. Nobody gets lists that were saved for somebody else, and
// everybody gets his own.
func TestSavedListsOfOneAreNeverShownToAnother(t *testing.T) {
	d := newSCDeck(t)
	d.profile(7)
	s := d.start()
	if got := d.shows(s); got != scLiked+"|Public 7" {
		t.Fatalf("the profile without a login shows %q", got)
	}
	d.signIn(s, 7, "7")
	if got := d.shows(s); got != scLiked+"|Public 7|PRIVATE 7" {
		t.Fatalf("signed in: %q", got)
	}
	s.Close()
	if got := d.afterRestart(); got != scLiked+"|Public 7|PRIVATE 7" {
		t.Errorf("the DJ's own lists after a restart: %q", got)
	}
	djFile, err := os.ReadFile(filepath.Join(d.state, "soundcloud-token.json"))
	if err != nil {
		t.Fatal(err)
	}

	s = d.start()
	if err := s.forgetOwner("soundcloud"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	d.profile(7)
	if got := d.afterRestart(); got != scLiked+"|Public 7" {
		t.Errorf("signed out, a guest types the DJ's profile: %q", got)
	}

	s = d.start()
	d.signIn(s, 8, "8")
	s.Close()
	if got := d.afterRestart(); strings.Contains(got, "7") || strings.Contains(got, "Public") {
		t.Errorf("another DJ sees %q", got)
	}
	d.profile(7) // the login of 8 beside the profile of 7
	if got := d.afterRestart(); strings.Contains(got, "7") {
		t.Errorf("another DJ beside this profile sees %q", got)
	}

	// The login as an earlier version of ours writes it, which knows no names: it is found
	// neither under the DJ's own name nor under the profile's.
	var file map[string]any
	if err := json.Unmarshal(djFile, &file); err != nil || file["user_login_id"] == nil {
		t.Fatalf("no name in the file: %v", err)
	}
	delete(file, "user_login_id")
	old, _ := json.Marshal(file)
	if err := os.WriteFile(filepath.Join(d.state, "soundcloud-token.json"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := d.afterRestart(); strings.Contains(got, "Public") || strings.Contains(got, "PRIVATE") {
		t.Errorf("a login without a name sees %q", got)
	}
}

// The DJ signs in while the lists of a public profile are still loading; the rest of the
// load is made with his login. His private lists were saved under the profile's name.
func TestSigningInDuringALoadDoesNotFileItUnderTheProfile(t *testing.T) {
	for name, signOut := range map[string]bool{"signed in": false, "signed in and out again": true} {
		t.Run(name, func(t *testing.T) {
			d := newSCDeck(t)
			d.profile(7)
			s := d.start()
			var second atomic.Bool
			during := func() {
				d.signIn(s, 7, "7")
				second.Store(true)
			}
			d.during.Store(&during)
			first := d.shows(s)
			if !second.Load() {
				t.Fatal("nobody signed in during the load")
			}
			if strings.Contains(first, "PRIVATE") {
				t.Errorf("the request of the profile was answered with %q", first)
			}
			if signOut {
				if err := s.forgetOwner("soundcloud"); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			if err := os.Remove(filepath.Join(d.state, "soundcloud-token.json")); err != nil {
				t.Fatal(err)
			}
			d.profile(7)
			if got := d.afterRestart(); strings.Contains(got, "PRIVATE") {
				t.Errorf("a guest types the profile: %q", got)
			}
		})
	}
}

// shifting is an account that becomes another one while its lists are asked for.
type shifting struct {
	ownLists
	account *atomic.Value
	during  func()
}

func (p shifting) CacheNamespace() string { return p.account.Load().(string) }

func (p shifting) Playlists(ctx context.Context) ([]providers.Playlist, error) {
	if p.during != nil {
		p.during()
	}
	return p.ownLists.Playlists(ctx)
}

func (p shifting) Tracks(ctx context.Context, _ string) ([]providers.Track, error) {
	if p.during != nil {
		p.during()
	}
	return []providers.Track{{ID: "1", Title: "PRIVATE", Provider: "deezer"}}, p.err
}

func (p shifting) Search(ctx context.Context, _ string) ([]providers.Track, error) {
	return p.Tracks(ctx, "")
}

func (p shifting) SearchPlaylists(ctx context.Context, _ string) ([]providers.Playlist, error) {
	return p.Playlists(ctx)
}

// Every service and every kind of answer: what a load brings after the login changed, or
// after a sign-out made the name what it was, is filed for nobody and given to nobody.
func TestALoadThatOutlivesItsLoginIsFiledForNobody(t *testing.T) {
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("scope=deezer\nlang=en\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, back := range map[string]bool{"another login": false, "and back": true} {
		t.Run(name, func(t *testing.T) {
			s := New(Config{UIDir: uiDir, StateDir: t.TempDir(), Factory: func(string, bool, string) (providers.Provider, error) { return nil, errors.New("unconfigured") }}, nil)
			defer s.Close()
			var account atomic.Value
			during := func() {
				account.Store("7:login")
				if back {
					_ = s.forgetOwner("tidal") // any sign-out: it is counted before the login goes
					account.Store("7")
				}
			}
			dj := shifting{ownLists{lists: []providers.Playlist{{ID: "1", Title: "PRIVATE"}}}, &account, during}
			guest := shifting{ownLists{err: providers.StatusError(503)}, &account, nil}
			guest.ownLists.lists = nil
			ctx := t.Context()
			for kind, ask := range map[string]func(shifting) int{
				"lists": func(p shifting) int {
					l, _ := s.tidal.browseLists(ctx, &Session{ID: "x", Provider: "deezer", p: p})
					return len(l)
				},
				"search tracks": func(p shifting) int {
					l, _ := s.tidal.searchTracks(ctx, "deezer", "x", p, "q")
					return len(l)
				},
				"search lists": func(p shifting) int {
					l, _ := s.tidal.searchLists(ctx, "deezer", "x", p, "q")
					return len(l)
				},
				"tracks": func(p shifting) int {
					l, _ := s.tidal.browseTracks(ctx, "deezer", "x", p, "1")
					return len(l)
				},
			} {
				account.Store("7")
				if n := ask(dj); n != 0 {
					t.Errorf("%s: the request made without the login got %d rows of it", kind, n)
				}
				account.Store("7")
				if kind == "tracks" || kind == "search tracks" {
					continue // the guest's stand-in below gives rows of its own here
				}
				if n := ask(guest); n != 0 {
					t.Errorf("%s: a guest who types the profile gets %d rows of the login", kind, n)
				}
			}
			files, _ := filepath.Glob(filepath.Join(s.cfg.StateDir, "cache", "browse-v1", "*.json"))
			if len(files) != 0 {
				t.Errorf("%d files were saved", len(files))
			}
		})
	}
}

// Logins copied from another deck, and the copy undone: the lists saved for this deck's own
// login are not shown to the copied one, and are there again afterwards.
func TestSavedListsAndACopiedLogin(t *testing.T) {
	d := newSCDeck(t)
	s := d.start()
	d.signIn(s, 7, "7")
	if got := d.shows(s); !strings.Contains(got, "PRIVATE 7") {
		t.Fatalf("signed in: %q", got)
	}
	defer s.Close()
	b := deckShareBundle{SoundCloud: &deckShareSoundCloud{UserID: 8, Username: "dj8", ClientID: "app", Secret: "s", Token: "login-8"}}
	before := map[string]copyFileSnapshot{}
	for _, p := range s.deckShareBundleFilePaths(b) {
		snap, err := snapshotDeckShareFile(p)
		if err != nil {
			t.Fatal(err)
		}
		before[p] = snap
	}
	nas := s.loadNASFileLocked()
	d.down.Store(true)
	if _, _, _, err := s.applyDeckShareBundle("peer", b, ""); err != nil {
		t.Fatal(err)
	}
	s.reloadAfterDeckShare(nas, []string{"soundcloud"})
	if got := d.shows(s); strings.Contains(got, "7") {
		t.Errorf("the copied login sees %q", got)
	}
	if err := restoreDeckSharePaths(before); err != nil {
		t.Fatal(err)
	}
	s.reloadAfterDeckShare(nas, []string{"soundcloud"})
	if got := d.shows(s); got != scLiked+"|Public 7|PRIVATE 7" {
		t.Errorf("the copy undone: %q", got)
	}
}

// Nothing can be written: no list is saved, and none is missing while the service answers.
func TestListsWithoutRoomOnTheDisk(t *testing.T) {
	d := newSCDeck(t)
	if err := os.WriteFile(filepath.Join(d.state, "cache"), nil, 0o600); err != nil { // a file where the folder should be
		t.Fatal(err)
	}
	s := d.start()
	d.signIn(s, 7, "7")
	if got := d.shows(s); got != scLiked+"|Public 7|PRIVATE 7" {
		t.Errorf("no room: %q", got)
	}
	s.Close()
	if got := d.afterRestart(); strings.Contains(got, "PRIVATE") || !strings.Contains(got, "List incomplete") {
		t.Errorf("no room, after a restart: %q", got)
	}
}
