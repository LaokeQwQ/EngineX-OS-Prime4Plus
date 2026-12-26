package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A login that is given carries a name of its own: a pasted Beatport login, or one from a
// relay or another deck, never brings the name of the deck it was copied from.
func TestAPastedLoginGetsItsOwnName(t *testing.T) {
	theirs := &Beatport{Path: filepath.Join(t.TempDir(), "beatport.json")}
	if err := theirs.SetToken(BeatportToken{Access: "a", Refresh: "r"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(theirs.Path)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := ParseBeatportToken(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	ours := &Beatport{Path: filepath.Join(t.TempDir(), "beatport.json")}
	if err := ours.SetToken(tok); err != nil || ours.CacheNamespace() == "" || ours.CacheNamespace() == theirs.CacheNamespace() {
		t.Errorf("the copy is named %q, the one it was made from %q, %v", ours.CacheNamespace(), theirs.CacheNamespace(), err)
	}
	if err := ours.Forget(); err != nil || ours.CacheNamespace() != "" {
		t.Errorf("signed out: %q, %v", ours.CacheNamespace(), err)
	}
}

// readOnly is a file that can be read and not written: its folder takes no new files, as a
// full or read-only /data. (Permissions would not stop a test that runs as root.)
func readOnly(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "login.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	fixed := fmt.Sprintf("/proc/self/fd/%d", f.Fd())
	if _, err := os.Stat(fixed); err != nil {
		t.Skip("needs /proc")
	}
	return fixed
}

// The name of an earlier version's login cannot be written down on a full or read-only
// /data: the login works all the same, has one name until the deck is switched off, and
// another after the next start (no saved lists, and nobody else's).
func TestAFullDiskOnlyLosesTheSavedLists(t *testing.T) {
	bp := readOnly(t, `{"access_token":"x","refresh_token":"y"}`)
	b := &Beatport{Path: bp}
	first := b.CacheNamespace()
	if first == "" || b.CacheNamespace() != first || b.Token().Access != "x" || b.Token().Refresh != "y" {
		t.Errorf("Beatport: %q then %q, %+v", first, b.CacheNamespace(), b.Token())
	}
	if next := (&Beatport{Path: bp}).CacheNamespace(); next == "" || next == first {
		t.Errorf("Beatport: the next start has the name %q, the one before %q", next, first)
	}
	const saved = `{"client_id":"app","access_token":"a","user_access_token":"x","user_refresh_token":"y"}`
	sc := readOnly(t, saved)
	name := func(a *SoundCloudAuth) string {
		return (&SoundCloud{ClientID: "app", Secret: "s", Auth: a, UserID: 7}).CacheNamespace()
	}
	a := &SoundCloudAuth{Path: sc}
	first = name(a)
	if first == "" || name(a) != first || !a.HasUser() {
		t.Errorf("SoundCloud: %q then %q", first, name(a))
	}
	if next := name(&SoundCloudAuth{Path: sc}); next == "" || next == first {
		t.Errorf("SoundCloud: the next start has the name %q, the one before %q", next, first)
	}
	// The old file is whole: a failed write never costs the login.
	if raw, err := os.ReadFile(sc); err != nil || string(raw) != saved {
		t.Errorf("the login file is %q, %v", raw, err)
	}
	// Signed in as another account while nothing can be written: another name at once.
	if err := a.SetUser("z", "z", time.Now().Add(time.Hour)); err == nil {
		t.Error("a login that was not saved says it was")
	}
	if name(a) == first {
		t.Error("another login has the name of the one before")
	}
}

// Deezer: a public profile and the login of the same user are two; nobody can type the
// name of a login where a profile number is asked for.
func TestDeezerProfileIsNotItsLogin(t *testing.T) {
	login := (&Deezer{UserID: "7", ARL: "secret"}).CacheNamespace()
	if login == (&Deezer{UserID: "7"}).CacheNamespace() || login == (&Deezer{UserID: "7", ARL: "other"}).CacheNamespace() || IsDeezerUserID(login) {
		t.Errorf("the login of user 7 is filed as %q", login)
	}
}
